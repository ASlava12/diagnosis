package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestKeyChangeCancelsExistingStream(t *testing.T) {
	h := new(rotatingHandler)
	started, done := make(chan struct{}), make(chan struct{})
	h.replace(t.Context(), func(ctx context.Context) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(started); <-r.Context().Done(); close(done) })
	})
	go h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/sse", nil))
	<-started
	h.replace(t.Context(), func(ctx context.Context) http.Handler { return http.NotFoundHandler() })
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("old stream survived key replacement")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/sse", nil))
	if w.Code != 404 {
		t.Fatal(w.Code)
	}
}
