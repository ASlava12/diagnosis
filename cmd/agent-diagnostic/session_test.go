package main

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ASlava12/diagnosis/internal/config"
	"github.com/ASlava12/diagnosis/internal/diag"
	"github.com/ASlava12/diagnosis/internal/mcpserver"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestRotationReleasesIdleSessions(t *testing.T) {
	for _, timeout := range []time.Duration{0, 5 * time.Minute} {
		t.Run(timeout.String(), func(t *testing.T) {
			var router rotatingHandler
			var srv *mcp.Server
			router.replace(t.Context(), func(ctx context.Context) http.Handler {
				srv = mcpserver.NewServer(mcpserver.Options{WatchContext: ctx, Name: "test", Version: "1", Diag: diag.DefaultService(0)})
				return transportHandler(ctx, &config.Config{Transport: "streamable", Path: "/mcp", SessionTimeout: timeout}, slog.New(slog.DiscardHandler), srv)
			})
			count := func() int {
				n := 0
				for range srv.Sessions() {
					n++
				}
				return n
			}
			defer func() {
				for session := range srv.Sessions() {
					session.Close()
				}
			}()
			before := runtime.NumGoroutine()
			for range 32 {
				req := httptest.NewRequest("POST", "http://127.0.0.1/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`))
				req.Header.Set("Accept", "application/json, text/event-stream")
				req.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				router.ServeHTTP(w, req)
				if w.Code != 200 || w.Header().Get("Mcp-Session-Id") == "" {
					t.Fatalf("%d: %s", w.Code, w.Body.String())
				}
			}
			if count() != 32 {
				t.Fatal(count())
			}
			router.replace(t.Context(), func(context.Context) http.Handler { return http.NotFoundHandler() })
			deadline := time.Now().Add(2 * time.Second)
			for count() != 0 && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			runtime.GC()
			t.Logf("idle sessions after rotation: %d, goroutines before/after: %d/%d", count(), before, runtime.NumGoroutine())
			if count() != 0 {
				t.Error("idle sessions retained after key rotation")
			}
		})
	}
}
