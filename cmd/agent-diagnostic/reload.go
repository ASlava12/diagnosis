package main

import (
	"context"
	"net/http"
	"sync/atomic"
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
