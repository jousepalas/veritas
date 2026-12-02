// Package llm talks to LLM providers. Two wire formats cover everything:
// OpenAI-compatible chat completions (Gemini, OpenRouter, Mistral, Ollama)
// and the Anthropic Messages API. A router picks a provider per agent and
// falls back to the next configured provider on rate limits or errors.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"veritas/internal/store"
)

// Message is a chat message.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Request is a completion request.
type Request struct {
	Agent       string
	System      string
	Messages    []Message
	JSON        bool
	MaxTokens   int
	Temperature float64
}

// Client completes requests.
type Client interface {
	Complete(ctx context.Context, req Request) (string, error)
}

// KeyFunc returns the API key for a provider key.
type KeyFunc func(provider string) string

// Router routes agents to providers.
type Router struct {
	Global func() store.GlobalConfig
	Keys   KeyFunc
	HTTP   *http.Client
	mu     sync.Mutex
	last   map[string]time.Time
	// Override lets tests inject a fake client.
	Override Client
}

// NewRouter builds a router.
func NewRouter(global func() store.GlobalConfig, keys KeyFunc) *Router {
	return &Router{Global: global, Keys: keys, HTTP: &http.Client{Timeout: 180 * time.Second}, last: map[string]time.Time{}}
}

// ErrNoProvider means nothing is configured.
var ErrNoProvider = errors.New("nenhum fornecedor de IA configurado: adicione uma chave em Configurações → IA")

// Usable returns providers that can be called, in configured order.
func (r *Router) Usable() []store.Provider {
	var out []store.Provider
	for _, p := range r.Global().Providers {
		if !p.Enabled {
			continue
		}
		if p.NeedsKey && r.Keys(p.Key) == "" {
			continue
		}
		out = append(out, p)
	}
	return out
}

// Order returns the provider order for an agent given profile routes.
func (r *Router) Order(agent string, profileRoutes map[string]string) []store.Provider {
	usable := r.Usable()
	pref := profileRoutes[agent]
	if pref == "" {
		pref = r.Global().AgentRoutes[agent]
	}
	if pref == "" {
		return usable
	}
	var first []store.Provider
	var rest []store.Provider
	for _, p := range usable {
		if p.Key == pref {
			first = append(first, p)
		} else {
			rest = append(rest, p)
		}
	}
	return append(first, rest...)
}

// Bound is a Client bound to a profile's routes.
type Bound struct {
	R      *Router
	Routes map[string]string
}

// Complete implements Client.
func (b Bound) Complete(ctx context.Context, req Request) (string, error) {
	return b.R.Complete(ctx, req, b.Routes)
}

// Complete runs a request with fallback.
func (r *Router) Complete(ctx context.Context, req Request, routes map[string]string) (string, error) {
	if r.Override != nil {
		return r.Override.Complete(ctx, req)
	}
	order := r.Order(req.Agent, routes)
	if len(order) == 0 {
		return "", ErrNoProvider
	}
	var errs []string
	for _, p := range order {
		out, err := r.call(ctx, p, req)
		if err == nil {
			return out, nil
		}
		errs = append(errs, p.Label+": "+err.Error())
		if ctx.Err() != nil {
			break
		}
	}
	return "", errors.New(strings.Join(errs, " | "))
}

// Test sends a tiny prompt to one provider.
func (r *Router) Test(ctx context.Context, key string) (string, error) {
	for _, p := range r.Global().Providers {
		if p.Key == key {
			if p.NeedsKey && r.Keys(p.Key) == "" {
				return "", fmt.Errorf("%s: sem chave de API guardada. Cole a chave em Configurações → IA", p.Label)
			}
			return r.call(ctx, p, Request{Agent: "test", Messages: []Message{{Role: "user", Content: "Reply with the single word: OK"}}, MaxTokens: 20})
		}
	}
	return "", fmt.Errorf("fornecedor %s não existe", key)
}

func (r *Router) wait(ctx context.Context, p store.Provider) error {
	if p.MinIntervalMs <= 0 {
		return nil
	}
	r.mu.Lock()
	next := r.last[p.Key].Add(time.Duration(p.MinIntervalMs) * time.Millisecond)
	now := time.Now()
	if next.Before(now) {
		next = now
	}
	r.last[p.Key] = next
	r.mu.Unlock()
	d := time.Until(next)
	if d <= 0 {
		return nil
	}
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type httpErr struct {
	code int
	body string
}

func (e httpErr) Error() string {
	b := e.body
	if len(b) > 300 {
		b = b[:300]
	}
	return fmt.Sprintf("HTTP %d: %s", e.code, b)
}

func (r *Router) call(ctx context.Context, p store.Provider, req Request) (string, error) {
	backoff := 5 * time.Second
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if err := r.wait(ctx, p); err != nil {
			return "", err
		}
		var out string
		var err error
		if p.Kind == "anthropic" {
			out, err = r.anthropic(ctx, p, req)
		} else {
			out, err = r.openai(ctx, p, req)
		}
		if err == nil {
			return out, nil
		}
		lastErr = err
		var he httpErr
		if errors.As(err, &he) && (he.code == 429 || he.code >= 500) {
			select {
			case <-time.After(backoff):
			case <-ctx.Done():
				return "", ctx.Err()
			}
			backoff *= 2
			continue
		}
		return "", err
	}
	return "", lastErr
}

func (r *Router) post(ctx context.Context, url string, headers map[string]string, body any) ([]byte, error) {
	b, _ := json.Marshal(body)
	hr, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	hr.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		hr.Header.Set(k, v)
	}
	resp, err := r.HTTP.Do(hr)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode >= 300 {
		return nil, httpErr{resp.StatusCode, string(data)}
	}
	return data, nil
}

func (r *Router) openai(ctx context.Context, p store.Provider, req Request) (string, error) {
	msgs := []map[string]string{}
	if req.System != "" {
		msgs = append(msgs, map[string]string{"role": "system", "content": req.System})
	}
	for _, m := range req.Messages {
		role := m.Role
		if role != "assistant" && role != "system" {
			role = "user"
		}
		msgs = append(msgs, map[string]string{"role": role, "content": m.Content})
	}
	body := map[string]any{"model": p.Model, "messages": msgs, "temperature": temp(req)}
	if req.MaxTokens > 0 {
		body["max_tokens"] = req.MaxTokens
	} else {
		body["max_tokens"] = 6000
	}
	if req.JSON && p.Key != "openrouter" {
		body["response_format"] = map[string]string{"type": "json_object"}
	}
	headers := map[string]string{}
	if k := r.Keys(p.Key); k != "" {
		headers["Authorization"] = "Bearer " + k
	}
	if p.Key == "openrouter" {
		headers["HTTP-Referer"] = "http://localhost"
		headers["X-Title"] = "Veritas"
	}
	url := strings.TrimRight(p.BaseURL, "/") + "/chat/completions"
	data, err := r.post(ctx, url, headers, body)
	var he httpErr
	if err != nil && errors.As(err, &he) && he.code == 400 && body["response_format"] != nil {
		// some providers/models reject JSON mode: retry without it
		delete(body, "response_format")
		data, err = r.post(ctx, url, headers, body)
	}
	if err != nil {
		return "", err
	}
	var resp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return "", fmt.Errorf("resposta inválida: %w", err)
	}
	if resp.Error != nil {
		return "", errors.New(resp.Error.Message)
	}
	if len(resp.Choices) == 0 {
		return "", errors.New("resposta vazia")
	}
	return resp.Choices[0].Message.Content, nil
}

func (r *Router) anthropic(ctx context.Context, p store.Provider, req Request) (string, error) {
	msgs := []map[string]string{}
	for _, m := range req.Messages {
		role := m.Role
		if role != "assistant" {
			role = "user"
		}
		msgs = append(msgs, map[string]string{"role": role, "content": m.Content})
	}
	max := req.MaxTokens
	if max == 0 {
		max = 6000
	}
	sys := req.System
	if req.JSON {
		sys += "\n\nRespond with a single valid JSON object and nothing else."
	}
	body := map[string]any{"model": p.Model, "max_tokens": max, "messages": msgs, "temperature": temp(req)}
	if sys != "" {
		body["system"] = sys
	}
	headers := map[string]string{"x-api-key": r.Keys(p.Key), "anthropic-version": "2023-06-01"}
	data, err := r.post(ctx, strings.TrimRight(p.BaseURL, "/")+"/v1/messages", headers, body)
	if err != nil {
		return "", err
	}
	var resp struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return "", err
	}
	var b strings.Builder
	for _, c := range resp.Content {
		if c.Type == "text" {
			b.WriteString(c.Text)
		}
	}
	return b.String(), nil
}

func temp(req Request) float64 {
	if req.Temperature > 0 {
		return req.Temperature
	}
	return 0.2
}

// ---------- JSON helpers ----------

var fenceRe = regexp.MustCompile("(?s)```(?:json)?\\s*(.*?)```")

// ExtractJSON pulls the first JSON object/array out of model output.
func ExtractJSON(s string) string {
	s = strings.TrimSpace(s)
	if m := fenceRe.FindStringSubmatch(s); m != nil {
		s = strings.TrimSpace(m[1])
	}
	start := strings.IndexAny(s, "{[")
	if start < 0 {
		return s
	}
	open := s[start]
	close := byte('}')
	if open == '[' {
		close = ']'
	}
	depth := 0
	inStr := false
	esc := false
	for i := start; i < len(s); i++ {
		c := s[i]
		if inStr {
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case open:
			depth++
		case close:
			depth--
			if depth == 0 {
				return s[start : i+1]
			}
		}
	}
	return s[start:]
}

// JSON completes a request and decodes the JSON answer into v, retrying once
// with the parse error fed back to the model.
func JSON(ctx context.Context, c Client, req Request, v any) error {
	req.JSON = true
	out, err := c.Complete(ctx, req)
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(ExtractJSON(out)), v); err == nil {
		return nil
	} else {
		req.Messages = append(req.Messages,
			Message{Role: "assistant", Content: out},
			Message{Role: "user", Content: "That was not valid JSON (" + err.Error() + "). Reply again with ONLY the corrected JSON object."})
		out2, err2 := c.Complete(ctx, req)
		if err2 != nil {
			return err2
		}
		if err3 := json.Unmarshal([]byte(ExtractJSON(out2)), v); err3 != nil {
			return fmt.Errorf("a IA devolveu JSON inválido: %w", err3)
		}
	}
	return nil
}
