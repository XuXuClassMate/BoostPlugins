package proxy

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/XuXuClassMate/BoostPlugins/go/internal/config"
)

type recorded struct {
	method  string
	path    string
	headers http.Header
	body    map[string]any
	raw     string
}

type fakeUpstream struct {
	mu       sync.Mutex
	requests []recorded
	handler  func(w http.ResponseWriter, r *http.Request, body map[string]any)
}

func (f *fakeUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	f.mu.Lock()
	f.requests = append(f.requests, recorded{r.Method, r.URL.Path, r.Header.Clone(), body, string(raw)})
	f.mu.Unlock()
	if f.handler != nil {
		f.handler(w, r, body)
		return
	}
	defaultUpstream(w, r, body)
}

func defaultUpstream(w http.ResponseWriter, r *http.Request, body map[string]any) {
	switch r.URL.Path {
	case "/v1/models":
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"object":"list","data":[
			{"id":"gemma-4-e4b","object":"model","owned_by":"lmstudio"},
			{"id":"text-embedding-nomic","object":"model","owned_by":"lmstudio"},
			{"id":"qwen3-8b","object":"model","owned_by":"lmstudio"}]}`)
	case "/v1/chat/completions":
		if stream, _ := body["stream"].(bool); stream {
			w.Header().Set("Content-Type", "text/event-stream")
			fl := w.(http.Flusher)
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hel\"}}]}\n\n")
			fl.Flush()
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"lo\"}}]}\n\ndata: [DONE]\n\n")
			fl.Flush()
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":"chatcmpl-1","object":"chat.completion","model":%q,`+
			`"choices":[{"index":0,"message":{"role":"assistant","content":"upstream answer\nFinal answer: B"},"finish_reason":"stop"}],`+
			`"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`, body["model"])
	default:
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"echo_path":%q}`, r.URL.Path)
	}
}

func newProxy(t *testing.T, up *fakeUpstream, tweak func(*config.Config)) (*httptest.Server, *httptest.Server) {
	t.Helper()
	upSrv := httptest.NewServer(up)
	t.Cleanup(upSrv.Close)
	cfg := config.Config{
		Host:         "127.0.0.1",
		Port:         0,
		Upstream:     upSrv.URL,
		Strategies:   []string{"auto", "math", "code", "check", "cot", "sc5", "think"},
		Parallel:     4,
		Timeout:      10 * time.Second,
		MaxBodyBytes: 1 << 20,
	}
	if tweak != nil {
		tweak(&cfg)
	}
	srv := httptest.NewServer(New(cfg, nil))
	t.Cleanup(srv.Close)
	return srv, upSrv
}

func post(t *testing.T, url, payload string, headers map[string]string) (int, http.Header, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(data)
}

func get(t *testing.T, url string, headers map[string]string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

const chatPayload = `{"model":"%s","messages":[{"role":"user","content":"2+2?"}]}`

func TestHealth(t *testing.T) {
	srv, _ := newProxy(t, &fakeUpstream{}, func(c *config.Config) { c.APIKey = "secret" })
	code, body := get(t, srv.URL+"/health", nil) // health is open even with auth on
	if code != 200 || !strings.Contains(body, `"status":true`) || !strings.Contains(body, `"cot"`) {
		t.Fatalf("code=%d body=%s", code, body)
	}
}

func TestModelsListing(t *testing.T) {
	srv, _ := newProxy(t, &fakeUpstream{}, nil)
	code, body := get(t, srv.URL+"/v1/models", nil)
	if code != 200 {
		t.Fatalf("code=%d body=%s", code, body)
	}
	var out struct {
		Data []struct {
			ID      string `json:"id"`
			OwnedBy string `json:"owned_by"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, m := range out.Data {
		ids[m.ID] = m.OwnedBy
	}
	// 3 base models + 2 non-embed models x 7 strategies
	if len(out.Data) != 3+14 {
		t.Fatalf("models = %d, want 17: %v", len(out.Data), ids)
	}
	if ids["gemma-4-e4b@cot"] != "boostplugins" || ids["qwen3-8b@think"] != "boostplugins" {
		t.Fatalf("variants missing: %v", ids)
	}
	if _, ok := ids["text-embedding-nomic@cot"]; ok {
		t.Fatal("embed model must not get strategy variants")
	}
	if ids["gemma-4-e4b"] != "lmstudio" {
		t.Fatalf("base model owned_by changed: %v", ids)
	}
}

func TestPassthroughPlainModel(t *testing.T) {
	up := &fakeUpstream{}
	srv, _ := newProxy(t, up, nil)
	code, _, body := post(t, srv.URL+"/v1/chat/completions", fmt.Sprintf(chatPayload, "gemma-4-e4b"), nil)
	if code != 200 || !strings.Contains(body, "upstream answer") {
		t.Fatalf("code=%d body=%s", code, body)
	}
	if up.requests[0].body["model"] != "gemma-4-e4b" {
		t.Fatalf("upstream model = %v", up.requests[0].body["model"])
	}
}

func TestPassthroughStreaming(t *testing.T) {
	srv, _ := newProxy(t, &fakeUpstream{}, nil)
	payload := `{"model":"gemma-4-e4b","stream":true,"messages":[{"role":"user","content":"hi"}]}`
	code, header, body := post(t, srv.URL+"/v1/chat/completions", payload, nil)
	if code != 200 || header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("code=%d ct=%q", code, header.Get("Content-Type"))
	}
	if !strings.Contains(body, "hel") || !strings.Contains(body, "[DONE]") {
		t.Fatalf("body=%s", body)
	}
}

func TestPassthroughOtherPath(t *testing.T) {
	srv, _ := newProxy(t, &fakeUpstream{}, nil)
	code, body := get(t, srv.URL+"/v1/embeddings", nil)
	if code != 200 || !strings.Contains(body, "/v1/embeddings") {
		t.Fatalf("code=%d body=%s", code, body)
	}
}

func TestCotViaProxy(t *testing.T) {
	up := &fakeUpstream{}
	srv, _ := newProxy(t, up, nil)
	code, _, body := post(t, srv.URL+"/v1/chat/completions", fmt.Sprintf(chatPayload, "gemma-4-e4b@cot"), nil)
	if code != 200 {
		t.Fatalf("code=%d body=%s", code, body)
	}
	var out struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct{ Content string } `json:"message"`
		} `json:"choices"`
		Usage map[string]int64 `json:"usage"`
		Boost struct {
			Strategy string  `json:"strategy"`
			Secs     float64 `json:"secs"`
		} `json:"boost"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	if out.Model != "gemma-4-e4b@cot" || out.Boost.Strategy != "cot" || out.Usage["total_tokens"] != 15 {
		t.Fatalf("out=%+v", out)
	}
	// Upstream saw the base model and the COT system prompt.
	req := up.requests[0]
	if req.body["model"] != "gemma-4-e4b" {
		t.Fatalf("upstream model = %v", req.body["model"])
	}
	msgs := req.body["messages"].([]any)
	sys := msgs[0].(map[string]any)["content"].(string)
	if !strings.Contains(sys, "Think through the problem step by step") {
		t.Fatalf("system = %q", sys)
	}
}

func TestStrategyStreamingSSE(t *testing.T) {
	srv, _ := newProxy(t, &fakeUpstream{}, nil)
	payload := `{"model":"gemma-4-e4b@cot","stream":true,"messages":[{"role":"user","content":"hi"}]}`
	code, header, body := post(t, srv.URL+"/v1/chat/completions", payload, nil)
	if code != 200 || header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("code=%d ct=%q body=%s", code, header.Get("Content-Type"), body)
	}
	if !strings.Contains(body, "chat.completion.chunk") || !strings.Contains(body, "data: [DONE]") {
		t.Fatalf("body=%s", body)
	}
}

func TestMathCode501(t *testing.T) {
	srv, _ := newProxy(t, &fakeUpstream{}, nil)
	for _, model := range []string{"m@math", "m@code", "m@code8", "m@code-quick"} {
		code, _, body := post(t, srv.URL+"/v1/chat/completions", fmt.Sprintf(chatPayload, model), nil)
		if code != http.StatusNotImplemented || !strings.Contains(body, "Python proxy") {
			t.Errorf("%s: code=%d body=%s", model, code, body)
		}
	}
}

func TestAutoToMath501(t *testing.T) {
	srv, _ := newProxy(t, &fakeUpstream{}, nil)
	payload := `{"model":"m@auto","messages":[{"role":"user","content":"Calculate 17 * 24 + 5"}]}`
	code, _, body := post(t, srv.URL+"/v1/chat/completions", payload, nil)
	if code != http.StatusNotImplemented {
		t.Fatalf("code=%d body=%s", code, body)
	}
}

func TestUnknownStrategy400(t *testing.T) {
	srv, _ := newProxy(t, &fakeUpstream{}, nil)
	code, _, body := post(t, srv.URL+"/v1/chat/completions", fmt.Sprintf(chatPayload, "m@bogus"), nil)
	if code != 400 || !strings.Contains(body, "unknown strategy bogus") {
		t.Fatalf("code=%d body=%s", code, body)
	}
}

func TestInvalidJSON400(t *testing.T) {
	srv, _ := newProxy(t, &fakeUpstream{}, nil)
	code, _, _ := post(t, srv.URL+"/v1/chat/completions", "{not json", nil)
	if code != 400 {
		t.Fatalf("code=%d", code)
	}
}

func TestAuth401AndOK(t *testing.T) {
	srv, _ := newProxy(t, &fakeUpstream{}, func(c *config.Config) { c.APIKey = "s3cret" })
	if code, _ := get(t, srv.URL+"/v1/models", nil); code != 401 {
		t.Fatalf("no key: code=%d", code)
	}
	if code, _ := get(t, srv.URL+"/v1/models", map[string]string{"Authorization": "Bearer wrong"}); code != 401 {
		t.Fatalf("wrong key: code=%d", code)
	}
	if code, _ := get(t, srv.URL+"/v1/models", map[string]string{"Authorization": "Bearer s3cret"}); code != 200 {
		t.Fatalf("bearer key: code=%d", code)
	}
	if code, _ := get(t, srv.URL+"/v1/models", map[string]string{"x-api-key": "s3cret"}); code != 200 {
		t.Fatalf("x-api-key: code=%d", code)
	}
}

func TestBodyLimit413(t *testing.T) {
	srv, _ := newProxy(t, &fakeUpstream{}, func(c *config.Config) { c.MaxBodyBytes = 64 })
	big := `{"model":"m","messages":[{"role":"user","content":"` + strings.Repeat("x", 500) + `"}]}`
	code, _, _ := post(t, srv.URL+"/v1/chat/completions", big, nil)
	if code != http.StatusRequestEntityTooLarge {
		t.Fatalf("code=%d", code)
	}
}

func TestUpstreamErrorPassthroughRaw(t *testing.T) {
	up := &fakeUpstream{handler: func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"error":{"message":"slow down"}}`)
	}}
	srv, _ := newProxy(t, up, nil)
	code, _, body := post(t, srv.URL+"/v1/chat/completions", fmt.Sprintf(chatPayload, "plain-model"), nil)
	if code != 429 || !strings.Contains(body, "slow down") {
		t.Fatalf("code=%d body=%s", code, body)
	}
}

func TestUpstreamErrorPassthroughStrategy(t *testing.T) {
	up := &fakeUpstream{handler: func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, `{"error":{"message":"model exploded"}}`)
	}}
	srv, _ := newProxy(t, up, nil)
	code, _, body := post(t, srv.URL+"/v1/chat/completions", fmt.Sprintf(chatPayload, "m@cot"), nil)
	if code != 500 || !strings.Contains(body, "model exploded") {
		t.Fatalf("code=%d body=%s", code, body)
	}
}

func TestUpstreamErrorBodyCapped(t *testing.T) {
	up := &fakeUpstream{handler: func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		w.WriteHeader(http.StatusBadGateway)
		fmt.Fprint(w, strings.Repeat("e", 200<<10))
	}}
	srv, _ := newProxy(t, up, nil)
	code, _, body := post(t, srv.URL+"/v1/chat/completions", fmt.Sprintf(chatPayload, "m@cot"), nil)
	if code != 502 || len(body) > 64<<10 {
		t.Fatalf("code=%d body len=%d", code, len(body))
	}
}

func TestHopHeadersAndCredentialHandling(t *testing.T) {
	up := &fakeUpstream{}
	srv, _ := newProxy(t, up, func(c *config.Config) {
		c.APIKey = "proxy-key"
		c.UpstreamKey = "upstream-key"
	})
	code, _, _ := post(t, srv.URL+"/v1/chat/completions", fmt.Sprintf(chatPayload, "plain"),
		map[string]string{
			"Authorization": "Bearer proxy-key",
			"Connection":    "X-Hop-Test",
			"X-Hop-Test":    "must-not-forward",
			"X-Custom":      "forward-me",
		})
	if code != 200 {
		t.Fatalf("code=%d", code)
	}
	h := up.requests[0].headers
	if h.Get("X-Hop-Test") != "" || h.Get("Connection") != "" {
		t.Fatalf("hop headers forwarded: %v", h)
	}
	if h.Get("X-Custom") != "forward-me" {
		t.Fatalf("custom header lost: %v", h)
	}
	if h.Get("Authorization") != "Bearer upstream-key" {
		t.Fatalf("upstream auth = %q (client key must not leak)", h.Get("Authorization"))
	}
}

func TestRateLimit429(t *testing.T) {
	srv, _ := newProxy(t, &fakeUpstream{}, func(c *config.Config) { c.RateLimitRPM = 3 })
	codes := []int{}
	for i := 0; i < 5; i++ {
		code, _ := get(t, srv.URL+"/v1/models", nil)
		codes = append(codes, code)
	}
	if codes[0] != 200 || codes[4] != 429 {
		t.Fatalf("codes=%v", codes)
	}
	// Health is exempt.
	if code, _ := get(t, srv.URL+"/health", nil); code != 200 {
		t.Fatalf("health code=%d", code)
	}
}

func TestCheckRepairViaProxy(t *testing.T) {
	calls := 0
	up := &fakeUpstream{handler: func(w http.ResponseWriter, r *http.Request, body map[string]any) {
		calls++
		content := "Hello, World"
		if calls > 1 {
			content = "hello world"
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%q}}],"usage":{"total_tokens":3}}`, content)
	}}
	srv, _ := newProxy(t, up, nil)
	payload := `{"model":"m@check","messages":[{"role":"user","content":"Say hi. Do not use commas. Write in lowercase letters."}]}`
	code, _, body := post(t, srv.URL+"/v1/chat/completions", payload, nil)
	if code != 200 || !strings.Contains(body, "hello world") || calls != 2 {
		t.Fatalf("code=%d calls=%d body=%s", code, calls, body)
	}
	if !strings.Contains(body, `"total_tokens":6`) {
		t.Fatalf("usage not summed: %s", body)
	}
}

func TestSCVotingViaProxy(t *testing.T) {
	var mu sync.Mutex
	i := 0
	answers := []string{"Final answer: B", "Final answer: A", "Final answer: B"}
	up := &fakeUpstream{handler: func(w http.ResponseWriter, r *http.Request, body map[string]any) {
		mu.Lock()
		a := answers[i%len(answers)]
		i++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%q}}],"usage":{"total_tokens":2}}`, a)
	}}
	srv, _ := newProxy(t, up, nil)
	code, _, body := post(t, srv.URL+"/v1/chat/completions", fmt.Sprintf(chatPayload, "m@sc3"), nil)
	if code != 200 || !strings.Contains(body, "Final answer: B") {
		t.Fatalf("code=%d body=%s", code, body)
	}
	if !strings.Contains(body, `"total_tokens":6`) {
		t.Fatalf("usage not summed: %s", body)
	}
}

func TestThinkFallbackViaProxy(t *testing.T) {
	up := &fakeUpstream{}
	srv, _ := newProxy(t, up, nil)
	code, _, _ := post(t, srv.URL+"/v1/chat/completions", fmt.Sprintf(chatPayload, "llama-3@think"), nil)
	if code != 200 {
		t.Fatalf("code=%d", code)
	}
	msgs := up.requests[0].body["messages"].([]any)
	sys := msgs[0].(map[string]any)["content"].(string)
	if !strings.Contains(sys, "step by step") {
		t.Fatalf("expected cot fallback system, got %q", sys)
	}
}
