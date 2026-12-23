// Package proxy is the HTTP front end: /health, /v1/models with virtual
// "<model>@<strategy>" variants, strategy handling for
// /v1/chat/completions, and raw passthrough (including streaming) for
// everything else. Mirrors proxy.py's Handler, plus Go-side hardening:
// optional bearer auth, per-IP rate limiting, request body limits, and
// hop-by-hop header stripping.
package proxy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/XuXuClassMate/BoostPlugins/go/internal/config"
	"github.com/XuXuClassMate/BoostPlugins/go/internal/strategy"
	"github.com/XuXuClassMate/BoostPlugins/go/internal/upstream"
)

// Server is the proxy HTTP handler.
type Server struct {
	cfg     config.Config
	client  *upstream.Client
	engine  *strategy.Engine
	limiter *rateLimiter
	log     *slog.Logger
}

// New builds a Server from cfg. log may be nil (discarded).
func New(cfg config.Config, log *slog.Logger) *Server {
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	client := upstream.New(cfg.Upstream, cfg.UpstreamKey, cfg.Timeout)
	return &Server{
		cfg:     cfg,
		client:  client,
		engine:  &strategy.Engine{Client: client, Parallel: cfg.Parallel},
		limiter: newRateLimiter(cfg.RateLimitRPM),
		log:     log,
	}
}

// HTTPServer returns an http.Server with timeouts suited to long LLM
// calls: header reads are bounded, but there is no WriteTimeout to kill
// slow generations or streams (upstream calls carry their own timeout).
func (s *Server) HTTPServer() *http.Server {
	return &http.Server{
		Addr:              s.cfg.Addr(),
		Handler:           s,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	rec := &statusRecorder{ResponseWriter: w}
	s.route(rec, r)
	// Method/path/status/ms only: never log prompts, bodies, or secrets.
	// Path excludes the query string, which may carry tokens.
	s.log.Info("request",
		"method", r.Method,
		"path", r.URL.Path,
		"status", rec.status(),
		"ms", time.Since(start).Milliseconds(),
	)
}

func (s *Server) route(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSuffix(r.URL.Path, "/")
	if r.Method == http.MethodGet && path == "/health" {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":     true,
			"strategies": s.cfg.Strategies,
		})
		return
	}
	if !s.authorized(r) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeError(w, http.StatusUnauthorized, "missing or invalid API key")
		return
	}
	if !s.limiter.allow(clientIP(r)) {
		w.Header().Set("Retry-After", "60")
		writeError(w, http.StatusTooManyRequests, "rate limit exceeded")
		return
	}

	switch {
	case r.Method == http.MethodGet && path == "/v1/models":
		s.handleModels(w, r)
	case r.Method == http.MethodPost && path == "/v1/chat/completions":
		s.handleChat(w, r)
	default:
		s.handleRaw(w, r)
	}
}

// authorized checks BOOST_API_KEY (when set) in constant time. Both the
// Authorization: Bearer header and x-api-key are accepted.
func (s *Server) authorized(r *http.Request) bool {
	if s.cfg.APIKey == "" {
		return true
	}
	presented := ""
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		presented = strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	}
	if presented == "" {
		presented = r.Header.Get("x-api-key")
	}
	want := sha256.Sum256([]byte(s.cfg.APIKey))
	got := sha256.Sum256([]byte(presented))
	return subtle.ConstantTimeCompare(want[:], got[:]) == 1
}

func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	models, err := s.client.Models(r.Context())
	if err != nil {
		s.writeUpstreamError(w, err)
		return
	}
	data := make([]map[string]any, 0, len(models)*(len(s.cfg.Strategies)+1))
	data = append(data, models...)
	for _, m := range models {
		id, _ := m["id"].(string)
		if id == "" || strings.Contains(strings.ToLower(id), "embed") {
			continue
		}
		for _, strat := range s.cfg.Strategies {
			variant := make(map[string]any, len(m)+1)
			for k, v := range m {
				variant[k] = v
			}
			variant["id"] = id + "@" + strat
			variant["owned_by"] = "boostplugins"
			data = append(data, variant)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

func (s *Server) handleChat(w http.ResponseWriter, r *http.Request) {
	raw, ok := s.readBody(w, r)
	if !ok {
		return
	}
	var body map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&body); err != nil || body == nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	model, _ := body["model"].(string)
	at := strings.LastIndex(model, "@")
	if at < 0 { // plain model name: pass through untouched, incl. streaming
		s.proxyRaw(w, r, raw)
		return
	}
	baseModel, strat := model[:at], model[at+1:]
	if baseModel == "" || strat == "" {
		writeError(w, http.StatusBadRequest, "model must be \"<model>@<strategy>\"")
		return
	}
	body["model"] = baseModel
	stream, _ := body["stream"].(bool)

	start := time.Now()
	text, usage, err := s.engine.Run(r.Context(), strat, body)
	if err != nil {
		switch {
		case errors.Is(err, strategy.ErrUnknownStrategy):
			writeError(w, http.StatusBadRequest, "unknown strategy "+strat)
		case errors.Is(err, strategy.ErrNotImplemented):
			writeJSON(w, http.StatusNotImplemented, map[string]any{"error": map[string]any{
				"message": fmt.Sprintf("strategy %q is not implemented in the Go proxy (it needs the Python sandbox/test harness); use the Python proxy for @%s", strat, strat),
				"type":    "not_implemented",
				"code":    "strategy_not_implemented",
			}})
		default:
			s.writeUpstreamError(w, err)
		}
		return
	}
	if usage == nil {
		usage = upstream.Usage{}
	}
	respID := fmt.Sprintf("boost-%d", start.UnixMilli())

	if stream {
		s.writeStream(w, respID, model, text)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":      respID,
		"object":  "chat.completion",
		"created": start.Unix(),
		"model":   model,
		"choices": []map[string]any{{
			"index":         0,
			"message":       map[string]any{"role": "assistant", "content": text},
			"finish_reason": "stop",
		}},
		"usage": usage,
		"boost": map[string]any{
			"strategy": strat,
			"secs":     math.Round(time.Since(start).Seconds()*100) / 100,
		},
	})
}

// writeStream emits the finished strategy answer as SSE chunks of 400
// runes, like proxy.py.
func (s *Server) writeStream(w http.ResponseWriter, respID, model, text string) {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)

	runes := []rune(text)
	for i := 0; i < len(runes); i += 400 {
		end := i + 400
		if end > len(runes) {
			end = len(runes)
		}
		ev := map[string]any{
			"id": respID, "object": "chat.completion.chunk", "model": model,
			"choices": []map[string]any{{
				"index":         0,
				"delta":         map[string]any{"content": string(runes[i:end])},
				"finish_reason": nil,
			}},
		}
		data, _ := json.Marshal(ev)
		fmt.Fprintf(w, "data: %s\n\n", data)
		_ = rc.Flush()
	}
	end := map[string]any{
		"id": respID, "object": "chat.completion.chunk", "model": model,
		"choices": []map[string]any{{
			"index":         0,
			"delta":         map[string]any{},
			"finish_reason": "stop",
		}},
	}
	data, _ := json.Marshal(end)
	fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", data)
	_ = rc.Flush()
}

func (s *Server) handleRaw(w http.ResponseWriter, r *http.Request) {
	var raw []byte
	if r.ContentLength != 0 {
		var ok bool
		if raw, ok = s.readBody(w, r); !ok {
			return
		}
	}
	s.proxyRaw(w, r, raw)
}

// proxyRaw forwards the request untouched and streams the response back
// with a flush per chunk. Upstream error statuses pass through with
// their body capped at upstream.MaxErrorBody.
func (s *Server) proxyRaw(w http.ResponseWriter, r *http.Request, raw []byte) {
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Timeout)
	defer cancel()

	var body io.Reader
	if raw != nil {
		body = bytes.NewReader(raw)
	}
	req, err := s.client.RawRequest(ctx, r.Method, r.URL.RequestURI(), body)
	if err != nil {
		writeError(w, http.StatusBadGateway, "upstream not reachable")
		return
	}
	copyHeaders(req.Header, r.Header, true)
	if raw != nil {
		req.ContentLength = int64(len(raw))
	}
	if ct := r.Header.Get("Content-Type"); ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	// RawRequest already set the upstream key; never forward the client's
	// credentials (they may be the proxy's own BOOST_API_KEY).
	if s.cfg.UpstreamKey != "" {
		req.Header.Set("Authorization", "Bearer "+s.cfg.UpstreamKey)
	}

	resp, err := s.client.HTTPClient.Do(req)
	if err != nil {
		writeError(w, http.StatusBadGateway, "upstream not reachable")
		return
	}
	defer resp.Body.Close()

	copyHeaders(w.Header(), resp.Header, false)
	if resp.StatusCode >= 400 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, upstream.MaxErrorBody))
		w.Header().Set("Content-Length", strconv.Itoa(len(errBody)))
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(errBody)
		return
	}
	w.WriteHeader(resp.StatusCode)
	flushCopy(w, resp.Body)
}

func flushCopy(w http.ResponseWriter, src io.Reader) {
	rc := http.NewResponseController(w)
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			_ = rc.Flush()
		}
		if err != nil {
			return
		}
	}
}

// readBody reads the request body up to the configured limit (413 beyond).
func (s *Server) readBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if r.ContentLength > s.cfg.MaxBodyBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return nil, false
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, s.cfg.MaxBodyBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "could not read request body")
		return nil, false
	}
	if int64(len(raw)) > s.cfg.MaxBodyBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return nil, false
	}
	return raw, true
}

// writeUpstreamError passes an upstream HTTP error through (status +
// capped body); anything else becomes a 502 without internal detail.
func (s *Server) writeUpstreamError(w http.ResponseWriter, err error) {
	var httpErr *upstream.HTTPError
	if errors.As(err, &httpErr) {
		if httpErr.ContentType != "" {
			w.Header().Set("Content-Type", httpErr.ContentType)
		} else {
			w.Header().Set("Content-Type", "application/json")
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(httpErr.Body)))
		w.WriteHeader(httpErr.Status)
		_, _ = w.Write(httpErr.Body)
		return
	}
	writeError(w, http.StatusBadGateway, "upstream error")
}

var hopHeaders = map[string]bool{
	"Connection":          true,
	"Keep-Alive":          true,
	"Proxy-Authenticate":  true,
	"Proxy-Authorization": true,
	"Te":                  true,
	"Trailer":             true,
	"Transfer-Encoding":   true,
	"Upgrade":             true,
	"Content-Length":      true,
}

// copyHeaders copies headers minus hop-by-hop ones (including any named
// by the Connection header). For requests it also drops client
// credentials.
func copyHeaders(dst, src http.Header, isRequest bool) {
	named := map[string]bool{}
	for _, v := range src.Values("Connection") {
		for _, name := range strings.Split(v, ",") {
			named[http.CanonicalHeaderKey(strings.TrimSpace(name))] = true
		}
	}
	for k, vs := range src {
		ck := http.CanonicalHeaderKey(k)
		if hopHeaders[ck] || named[ck] {
			continue
		}
		if isRequest && (ck == "Authorization" || ck == "X-Api-Key") {
			continue
		}
		for _, v := range vs {
			dst.Add(ck, v)
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, obj any) {
	data, _ := json.Marshal(obj)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]any{"message": message}})
}

func clientIP(r *http.Request) string {
	// RemoteAddr only: X-Forwarded-For is not trusted (the proxy is meant
	// to sit on localhost or behind a trusted front end that sets limits).
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

type statusRecorder struct {
	http.ResponseWriter
	code  int
	wrote bool
}

func (r *statusRecorder) WriteHeader(code int) {
	if !r.wrote {
		r.code = code
		r.wrote = true
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if !r.wrote {
		r.WriteHeader(http.StatusOK)
	}
	return r.ResponseWriter.Write(b)
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (r *statusRecorder) status() int {
	if r.code == 0 {
		return http.StatusOK
	}
	return r.code
}

// rateLimiter is a simple per-IP token bucket: capacity = RPM tokens,
// refilled at RPM/60 per second. rpm <= 0 disables it.
type rateLimiter struct {
	mu      sync.Mutex
	rpm     int
	buckets map[string]*bucket
}

type bucket struct {
	tokens float64
	last   time.Time
}

func newRateLimiter(rpm int) *rateLimiter {
	return &rateLimiter{rpm: rpm, buckets: map[string]*bucket{}}
}

func (l *rateLimiter) allow(ip string) bool {
	if l.rpm <= 0 {
		return true
	}
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.buckets) > 10000 { // bound memory under IP churn
		for k, b := range l.buckets {
			if now.Sub(b.last) > 10*time.Minute {
				delete(l.buckets, k)
			}
		}
	}
	b, ok := l.buckets[ip]
	if !ok {
		b = &bucket{tokens: float64(l.rpm), last: now}
		l.buckets[ip] = b
	}
	b.tokens += now.Sub(b.last).Seconds() * float64(l.rpm) / 60
	if b.tokens > float64(l.rpm) {
		b.tokens = float64(l.rpm)
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}
