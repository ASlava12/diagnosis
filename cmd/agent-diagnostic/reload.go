package main

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Replace authorization and both MCP transports together. A session must
// never survive revocation or a change to the key's visibility scope.
type generation struct {
	ctx     context.Context
	cancel  context.CancelFunc
	handler http.Handler
}
type rotatingHandler struct{ current atomic.Pointer[generation] }

func (h *rotatingHandler) replace(parent context.Context, build func(context.Context) http.Handler) {
	ctx, cancel := context.WithCancel(parent)
	next := &generation{ctx, cancel, build(ctx)}
	if old := h.current.Swap(next); old != nil {
		old.cancel()
	}
}

func (h *rotatingHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g := h.current.Load()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(g.ctx, cancel)
	defer stop()
	if g.ctx.Err() != nil {
		http.Error(w, "session expired", http.StatusUnauthorized)
		return
	}
	g.handler.ServeHTTP(w, r.WithContext(ctx))
}

// The SDK detaches stateful sessions from the HTTP request context. Wait
// for initializations already in flight before taking the final snapshot.
// Existing streams must remain free to unwind when their request is canceled.
func generationSessions(ctx context.Context, srv *mcp.Server, next http.Handler) http.Handler {
	var initializing sync.RWMutex
	context.AfterFunc(ctx, func() {
		initializing.Lock()
		sessions := srv.Sessions()
		initializing.Unlock()
		for session := range sessions {
			session.Close()
		}
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.Header.Get("Mcp-Session-Id") == "" {
			initializing.RLock()
			defer initializing.RUnlock()
			if ctx.Err() != nil {
				http.Error(w, "session expired", http.StatusUnauthorized)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
