package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCompleteStripsAndOverrides(t *testing.T) {
	var got map[string]any
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&got)
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"hi"}}],
			"usage":{"prompt_tokens":3,"total_tokens":5,"cost":0.5}}`)
	}))
	defer srv.Close()

	c := New(srv.URL, "upstream-key", 5*time.Second)
	body := map[string]any{
		"model": "m", "stream": true, "n": 4,
		"stream_options": map[string]any{"include_usage": true},
		"temperature":    0.2, "custom_field": "kept",
	}
	text, usage, err := c.Complete(context.Background(), body,
		[]Message{{Role: "user", Content: "hello"}},
		map[string]any{"temperature": 0.7})
	if err != nil {
		t.Fatal(err)
	}
	if text != "hi" {
		t.Fatalf("text=%q", text)
	}
	if usage["total_tokens"] != 5 || usage["prompt_tokens"] != 3 {
		t.Fatalf("usage=%v", usage)
	}
	if _, ok := usage["cost"]; ok {
		t.Fatal("non-integer usage must be dropped, like Python _sum")
	}
	if got["stream"] != false {
		t.Fatalf("stream=%v", got["stream"])
	}
	for _, k := range []string{"n", "stream_options"} {
		if _, ok := got[k]; ok {
			t.Fatalf("%s must be stripped", k)
		}
	}
	if got["temperature"] != 0.7 || got["custom_field"] != "kept" {
		t.Fatalf("got=%v", got)
	}
	if auth != "Bearer upstream-key" {
		t.Fatalf("auth=%q", auth)
	}
}

func TestCompleteContentParts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":[
			{"type":"text","text":"part one "},{"type":"text","text":"part two"}]}}],"usage":{}}`)
	}))
	defer srv.Close()
	c := New(srv.URL, "", 5*time.Second)
	text, _, err := c.Complete(context.Background(), map[string]any{"model": "m"},
		[]Message{{Role: "user", Content: "hi"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if text != "part one part two" {
		t.Fatalf("text=%q", text)
	}
}

func TestCompleteHTTPErrorCapped(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprint(w, strings.Repeat("x", 200<<10))
	}))
	defer srv.Close()
	c := New(srv.URL, "", 5*time.Second)
	_, _, err := c.Complete(context.Background(), map[string]any{"model": "m"},
		[]Message{{Role: "user", Content: "hi"}}, nil)
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) {
		t.Fatalf("err=%v", err)
	}
	if httpErr.Status != 503 || len(httpErr.Body) != MaxErrorBody {
		t.Fatalf("status=%d body=%d", httpErr.Status, len(httpErr.Body))
	}
}

func TestMessageExtraPreserved(t *testing.T) {
	var m Message
	raw := `{"role":"assistant","content":null,"tool_calls":[{"id":"1"}],"name":"bob"}`
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var round map[string]any
	_ = json.Unmarshal(out, &round)
	if round["name"] != "bob" || round["tool_calls"] == nil || round["role"] != "assistant" {
		t.Fatalf("round=%v", round)
	}
}

func TestSumUsage(t *testing.T) {
	got := Sum(Usage{"a": 1, "b": 2}, nil, Usage{"a": 3})
	if got["a"] != 4 || got["b"] != 2 {
		t.Fatalf("got=%v", got)
	}
}
