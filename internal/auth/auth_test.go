package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStoreAcceptsBearerAndHeader(t *testing.T) {
	s, err := New([]string{"secret"})
	if err != nil {
		t.Fatal(err)
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if FingerprintFromContext(r.Context()) == "" {
			t.Fatal("missing fingerprint")
		}
		w.WriteHeader(204)
	})
	mw := s.Middleware(h)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer secret")
	rec := httptest.NewRecorder()
	mw.ServeHTTP(rec, req)
	if rec.Code != 204 {
		t.Fatalf("bearer status = %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-API-Key", "secret")
	rec = httptest.NewRecorder()
	mw.ServeHTTP(rec, req)
	if rec.Code != 204 {
		t.Fatalf("x-api-key status = %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-API-Key", "wrong")
	rec = httptest.NewRecorder()
	mw.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad key status = %d", rec.Code)
	}
}

func TestStoreAcceptsHashedKey(t *testing.T) {
	h := HashKey("abc123")
	s, err := New([]string{h})
	if err != nil {
		t.Fatal(err)
	}
	if !s.HasKey("abc123") {
		t.Fatal("raw key should match hashed entry")
	}
	if s.HasKey("abc124") {
		t.Fatal("wrong key accepted")
	}
}

func TestLimitPerKey(t *testing.T) {
	s, err := New([]string{"first", "second"})
	if err != nil {
		t.Fatal(err)
	}
	h := s.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	send := func(key string) int {
		req := httptest.NewRequest("POST", "/mcp", nil)
		req.Header.Set("X-API-Key", key)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	limited := false
	for range 100 {
		if send("first") == 429 {
			limited = true
			break
		}
	}
	if !limited || send("second") != 204 {
		t.Fatal("expected independent key limits")
	}
}

func TestScopedKeys(t *testing.T) {
	if _, err := New([]string{"abc", "linux:" + HashKey("abc")}); err == nil {
		t.Fatal("ambiguous roles")
	}
	s, err := New([]string{"linux:" + HashKey("limited"), "full"})
	if err != nil {
		t.Fatal(err)
	}
	code := func(n int) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(n) })
	}
	h := s.Scoped(code(200), code(204))
	for key, want := range map[string]int{"limited": 204, "full": 200, "unknown": 401} {
		r := httptest.NewRequest("POST", "/mcp", nil)
		r.Header.Set("X-API-Key", key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatal(w.Code)
		}
	}
}

func TestConcurrentKeyLimit(t *testing.T) {
	s, _ := New([]string{"a", "b"})
	release := make(chan struct{})
	defer close(release)
	started := make(chan struct{}, 8)
	h := s.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") == "a" {
			started <- struct{}{}
			<-release
		}
		w.WriteHeader(204)
	}))
	send := func(key string) int {
		r := httptest.NewRequest("POST", "/mcp", nil)
		r.Header.Set("X-API-Key", key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for range 8 {
		go send("a")
		<-started
	}
	if send("a") != 429 || send("b") != 204 {
		t.Fatal("key isolation")
	}
}
