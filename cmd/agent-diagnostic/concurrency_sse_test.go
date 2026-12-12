package main

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// TestStreamDoesNotStarveRequestPool is the regression guard for finding 003.
// Previously a single never-returning GET (an idle /sse or streamable GET) held
// the only slot in a shared pool and forced every POST to 429. concurrencyLimit
// now gives GET/HEAD/OPTIONS their own pool, so a pinned stream must not block
// request handling.
func TestStreamDoesNotStarveRequestPool(t *testing.T) {
	release := make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			<-release // a long-lived stream, like an idle SSE connection
			w.WriteHeader(200)
			return
		}
		w.WriteHeader(200) // a normal POST request completes immediately
	})
	// request pool = 1, stream pool = 1
	h := concurrencyLimit(1, 1, handler)

	sseDone := make(chan int, 1)
	go func() {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/sse", nil))
		sseDone <- rec.Code
	}()
	time.Sleep(30 * time.Millisecond) // let the stream take its slot

	post := httptest.NewRecorder()
	h.ServeHTTP(post, httptest.NewRequest("POST", "/mcp", nil))
	if post.Code == http.StatusTooManyRequests {
		t.Fatalf("regression: idle GET /sse starved a POST (429)")
	}
	if post.Code != http.StatusOK {
		t.Fatalf("expected POST 200 while a stream is open, got %d", post.Code)
	}
	t.Logf("CONFIRMED FIXED: long-lived GET no longer pins the request pool; POST=%d", post.Code)

	close(release)
	if code := <-sseDone; code != 200 {
		t.Fatalf("released stream should end 200, got %d", code)
	}
}

// TestStreamPoolStillBoundsStreams proves the fix did not remove back-pressure:
// streams are now capped among themselves (stream pool = 1).
func TestStreamPoolStillBoundsStreams(t *testing.T) {
	release := make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
		w.WriteHeader(200)
	})
	h := concurrencyLimit(10, 1, handler) // plenty of request slots, one stream slot

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/sse", nil))
	}()
	time.Sleep(30 * time.Millisecond)

	second := httptest.NewRecorder()
	h.ServeHTTP(second, httptest.NewRequest("GET", "/sse", nil))
	if second.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 2nd stream to be capped (429), got %d", second.Code)
	}
	close(release)
	wg.Wait()
}
