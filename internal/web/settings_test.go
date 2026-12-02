package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"veritas/internal/app"
)

// The test button must use the key typed in the form, even if not saved before.
func TestProviderTestUsesSubmittedKey(t *testing.T) {
	var auth string
	calls := 0
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		auth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"OK"}}]}`))
	}))
	defer api.Close()
	a, err := app.New(t.TempDir(), "http://localhost:8080")
	if err != nil {
		t.Fatal(err)
	}
	post := func(f url.Values) string {
		req := httptest.NewRequest("POST", "http://localhost:8080/settings/test/openrouter", strings.NewReader(f.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", "http://localhost:8080")
		w := httptest.NewRecorder()
		New(a).ServeHTTP(w, req)
		loc, _ := url.QueryUnescape(w.Header().Get("Location"))
		return loc
	}
	f := url.Values{"order": {"openrouter,gemini"}, "en_openrouter": {"on"}, "url_openrouter": {api.URL}, "int_openrouter": {"0"}}
	if loc := post(f); calls != 0 || !strings.Contains(loc, "sem chave") {
		t.Fatalf("no key: calls=%d location=%q", calls, loc)
	}
	f.Set("key_openrouter", " sk-or-test ")
	if loc := post(f); auth != "Bearer sk-or-test" || !strings.Contains(loc, "Ligação OK") {
		t.Fatalf("auth=%q location=%q", auth, loc)
	}
	f.Del("key_openrouter")
	if post(f); calls != 2 || auth != "Bearer sk-or-test" {
		t.Fatalf("saved key not reused: calls=%d auth=%q", calls, auth)
	}
}

func TestCleanKey(t *testing.T) {
	const key = "sk-or-v1-abc123"
	for _, in := range []string{key, "Bearer " + key, `"` + key + `"`, "<" + key + ">", "OPENROUTER_API_KEY=" + key, "​" + key} {
		if got, err := cleanKey("openrouter", in); err != nil || got != key {
			t.Errorf("%q: got %q, %v", in, got, err)
		}
	}
	if _, err := cleanKey("openrouter", "AIzaSomething"); err == nil {
		t.Error("foreign key accepted")
	}
	if got, err := cleanKey("gemini", "AIzaSomething"); err != nil || got != "AIzaSomething" {
		t.Errorf("gemini key changed: %q, %v", got, err)
	}
}
