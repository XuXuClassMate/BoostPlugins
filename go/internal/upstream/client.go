// Package upstream is the OpenAI-compatible upstream client: the Go
// equivalent of proxy.py's upstream()/complete() helpers, with a shared
// transport for connection reuse and per-request context timeouts.
package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// MaxErrorBody caps how much of an upstream error body is passed through.
const MaxErrorBody = 64 << 10

// Usage is token usage summed across upstream calls. Only integer values
// are kept, matching proxy.py's _sum (isinstance(v, int)).
type Usage map[string]int64

// Sum adds usage maps together.
func Sum(us ...Usage) Usage {
	out := Usage{}
	for _, u := range us {
		for k, v := range u {
			out[k] += v
		}
	}
	return out
}

// HTTPError is a non-2xx upstream response, passed through to the client
// with its status and (capped) body.
type HTTPError struct {
	Status      int
	Body        []byte
	ContentType string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("upstream returned status %d", e.Status)
}

// Message is one chat message. Unknown fields (name, tool_calls, ...) are
// preserved verbatim in Extra so strategies can forward them untouched.
type Message struct {
	Role    string
	Content any // string, or structured content parts
	Extra   map[string]any
}

// ContentString returns the content if it is a plain string.
func (m Message) ContentString() (string, bool) {
	s, ok := m.Content.(string)
	return s, ok
}

// Clone copies the message (Extra is shallow-copied).
func (m Message) Clone() Message {
	out := m
	if m.Extra != nil {
		out.Extra = make(map[string]any, len(m.Extra))
		for k, v := range m.Extra {
			out.Extra[k] = v
		}
	}
	return out
}

func (m Message) MarshalJSON() ([]byte, error) {
	obj := make(map[string]any, len(m.Extra)+2)
	for k, v := range m.Extra {
		obj[k] = v
	}
	obj["role"] = m.Role
	if m.Content != nil {
		obj["content"] = m.Content
	}
	return json.Marshal(obj)
}

func (m *Message) UnmarshalJSON(data []byte) error {
	var obj map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&obj); err != nil {
		return err
	}
	m.Extra = map[string]any{}
	for k, v := range obj {
		switch k {
		case "role":
			m.Role, _ = v.(string)
		case "content":
			m.Content = v
		default:
			m.Extra[k] = v
		}
	}
	return nil
}

// ParseMessages extracts the messages array from a decoded request body.
func ParseMessages(body map[string]any) ([]Message, error) {
	raw, ok := body["messages"]
	if !ok {
		return nil, fmt.Errorf("request has no messages")
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("messages are not encodable: %w", err)
	}
	var msgs []Message
	if err := json.Unmarshal(data, &msgs); err != nil {
		return nil, fmt.Errorf("messages must be an array of message objects")
	}
	return msgs, nil
}

// Client talks to one OpenAI-compatible upstream.
type Client struct {
	BaseURL    string // no trailing slash
	APIKey     string // optional; sent as Authorization: Bearer
	Timeout    time.Duration
	HTTPClient *http.Client
}

// New builds a Client with a shared, connection-reusing transport.
// http.Client.Timeout is deliberately unset: the per-request context
// timeout governs, so long streaming responses are not cut by a
// whole-request deadline shorter than Timeout.
func New(baseURL, apiKey string, timeout time.Duration) *Client {
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   64,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	return &Client{
		BaseURL:    strings.TrimRight(baseURL, "/"),
		APIKey:     apiKey,
		Timeout:    timeout,
		HTTPClient: &http.Client{Transport: tr},
	}
}

func (c *Client) newRequest(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return nil, err
	}
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	return req, nil
}

// Complete is proxy.py's complete(): it forwards the request body minus
// stream/n/messages/stream_options, applies overrides, forces
// stream=false, and returns the assistant text plus usage.
func (c *Client) Complete(ctx context.Context, body map[string]any, messages []Message, overrides map[string]any) (string, Usage, error) {
	payload := make(map[string]any, len(body)+2)
	for k, v := range body {
		switch k {
		case "stream", "n", "messages", "stream_options":
			continue
		}
		payload[k] = v
	}
	for k, v := range overrides {
		payload[k] = v
	}
	payload["messages"] = messages
	payload["stream"] = false

	data, err := json.Marshal(payload)
	if err != nil {
		return "", nil, fmt.Errorf("encode upstream request: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	req, err := c.newRequest(ctx, http.MethodPost, "/v1/chat/completions", bytes.NewReader(data))
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", nil, readHTTPError(resp)
	}

	var out struct {
		Choices []struct {
			Message struct {
				Content any `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage map[string]any `json:"usage"`
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, 64<<20))
	dec.UseNumber()
	if err := dec.Decode(&out); err != nil {
		return "", nil, fmt.Errorf("decode upstream response: %w", err)
	}
	if len(out.Choices) == 0 {
		return "", nil, fmt.Errorf("upstream response has no choices")
	}
	return contentText(out.Choices[0].Message.Content), usageInts(out.Usage), nil
}

// Models fetches GET /v1/models and returns the raw model objects.
func (c *Client) Models(ctx context.Context) ([]map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	req, err := c.newRequest(ctx, http.MethodGet, "/v1/models", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, readHTTPError(resp)
	}
	var out struct {
		Data []map[string]any `json:"data"`
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, 16<<20))
	dec.UseNumber()
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("decode upstream models: %w", err)
	}
	return out.Data, nil
}

// RawRequest builds a passthrough request to the upstream. The caller sets
// headers and executes it with HTTPClient.
func (c *Client) RawRequest(ctx context.Context, method, requestURI string, body io.Reader) (*http.Request, error) {
	return c.newRequest(ctx, method, requestURI, body)
}

func readHTTPError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, MaxErrorBody))
	return &HTTPError{
		Status:      resp.StatusCode,
		Body:        body,
		ContentType: resp.Header.Get("Content-Type"),
	}
}

// contentText flattens message content: a plain string, or structured
// parts ({"type":"text","text":...}) joined together.
func contentText(content any) string {
	switch v := content.(type) {
	case string:
		return v
	case []any:
		var sb strings.Builder
		for _, part := range v {
			if m, ok := part.(map[string]any); ok {
				if t, ok := m["text"].(string); ok {
					sb.WriteString(t)
				}
			}
		}
		return sb.String()
	default:
		return ""
	}
}

func usageInts(raw map[string]any) Usage {
	out := Usage{}
	for k, v := range raw {
		if n, ok := v.(json.Number); ok {
			if i, err := n.Int64(); err == nil {
				out[k] = i
			}
		}
	}
	return out
}
