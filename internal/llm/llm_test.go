package llm

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"veritas/internal/store"
)

func TestExtractJSON(t *testing.T) {
	for in, want := range map[string]string{
		"```json\n{\"a\":1}\n```":            `{"a":1}`,
		"Sure! {\"a\":{\"b\":\"}\"}} thanks": `{"a":{"b":"}"}}`,
		"[1,2]":                              `[1,2]`,
	} {
		if got := ExtractJSON(in); got != want {
			t.Errorf("%q → %q", in, got)
		}
	}
}

func TestProvidersAndFallback(t *testing.T) {
	var seen []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		seen = append(seen, r.URL.Path+" "+r.Header.Get("Authorization")+r.Header.Get("x-api-key"))
		switch {
		case strings.HasPrefix(r.URL.Path, "/bad"):
			w.WriteHeader(401)
			w.Write([]byte(`{"error":{"message":"bad key"}}`))
		case strings.HasSuffix(r.URL.Path, "/v1/messages"):
			if !strings.Contains(string(b), `"system"`) {
				t.Errorf("anthropic body without system: %s", b)
			}
			w.Write([]byte(`{"content":[{"type":"text","text":"{\"ok\":true}"}]}`))
		case strings.Contains(string(b), "response_format"):
			w.WriteHeader(400)
			w.Write([]byte(`{"error":{"message":"response_format not supported"}}`))
		default:
			w.Write([]byte(`{"choices":[{"message":{"content":"{\"ok\":true}"}}]}`))
		}
	}))
	defer ts.Close()
	g := store.GlobalConfig{Providers: []store.Provider{
		{Key: "bad", Label: "Bad", Kind: "openai", BaseURL: ts.URL + "/bad", Model: "m", Enabled: true, NeedsKey: true},
		{Key: "oa", Label: "OA", Kind: "openai", BaseURL: ts.URL + "/oa", Model: "m", Enabled: true, NeedsKey: true},
		{Key: "an", Label: "AN", Kind: "anthropic", BaseURL: ts.URL, Model: "c", Enabled: true, NeedsKey: true},
	}, AgentRoutes: map[string]string{}}
	r := NewRouter(func() store.GlobalConfig { return g }, func(string) string { return "k" })
	var v struct{ OK bool }
	if err := JSON(context.Background(), Bound{R: r}, Request{Agent: "x", System: "s", Messages: []Message{{Role: "user", Content: "hi"}}}, &v); err != nil || !v.OK {
		t.Fatalf("fallback failed: %v %v %v", err, v, seen)
	}
	v.OK = false
	if err := JSON(context.Background(), Bound{R: r, Routes: map[string]string{"x": "an"}}, Request{Agent: "x", System: "s", Messages: []Message{{Role: "user", Content: "hi"}}}, &v); err != nil || !v.OK {
		t.Fatalf("anthropic route failed: %v", err)
	}
	if !strings.Contains(strings.Join(seen, "|"), "Bearer k") || !strings.Contains(strings.Join(seen, "|"), "/v1/messages k") {
		t.Fatalf("headers: %v", seen)
	}
}
