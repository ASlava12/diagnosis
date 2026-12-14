// Command agent-diagnostic serves read-only Linux diagnostics over MCP.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ASlava12/diagnosis/internal/auth"
	"github.com/ASlava12/diagnosis/internal/codemode"
	"github.com/ASlava12/diagnosis/internal/config"
	"github.com/ASlava12/diagnosis/internal/diag"
	"github.com/ASlava12/diagnosis/internal/mcpserver"
)

var version = "1.0.1"

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(version)
		return
	}
	check := len(os.Args) == 2 && os.Args[1] == "--check-config"
	if len(os.Args) > 1 && !check {
		logger.Error("unknown argument")
		os.Exit(2)
	}
	cfg, err := config.Load()
	if err != nil {
		logger.Error("configuration error", "error", err)
		os.Exit(2)
	}
	keys, err := auth.New(cfg.Keys)
	if err != nil {
		logger.Error("invalid API key configuration")
		os.Exit(2)
	}

	if check {
		if cfg.TLSEnabled() {
			if _, err := buildTLSConfig(cfg); err != nil {
				logger.Error("invalid TLS settings")
				os.Exit(2)
			}
			if _, err := tls.LoadX509KeyPair(cfg.TLSCertFile, cfg.TLSKeyFile); err != nil {
				logger.Error("invalid TLS certificate or key")
				os.Exit(2)
			}
		}
		fmt.Println("configuration valid")
		return
	}
	svc := diag.DefaultService(cfg.MaxOutputBytes)
	svc.Sandbox = "tsync"
	if os.Getenv("DIAG_SANDBOX") == "legacy" {
		svc.Sandbox = "legacy"
	}
	svc.Landlock = os.Getenv("DIAG_LANDLOCK") == "required"
	svc.ConfigureCodeModeLimits(codemode.Limits{
		MaxSteps:       cfg.MaxSteps,
		MaxIterations:  cfg.MaxIterations,
		MaxResultItems: cfg.MaxResultItems,
		MaxDepth:       cfg.MaxJSONDepth,
	})
	svc.Limits.MaxProcessScan = cfg.MaxProcessScan
	svc.Limits.MaxCPUSample = cfg.MaxCPUSample
	if runtime.GOOS != "linux" {
		logger.Warn("service is designed for Linux; local diagnostic sources may be unavailable", "goos", runtime.GOOS)
	}
	if _, err := os.Stat("/proc"); err != nil {
		logger.Warn("/proc is not available; Linux diagnostic tools will fail until run on a Linux host", "error", err)
	}

	watch, stopWatch := context.WithCancel(context.Background())
	defer stopWatch()
	svc.Warning, svc.Critical, svc.PressureWarning = float64(cfg.Warning), float64(cfg.Critical), float64(cfg.PressureWarning)
	svc.Compact = cfg.Mode == "compact"
	if cfg.History {
		svc.EnableHistory(watch)
	}
	svc.Version = version
	router := new(rotatingHandler)
	installKeys := func(keys *auth.Store) {
		router.replace(watch, func(generation context.Context) http.Handler {
			makeServer := func(svc *diag.Service) http.Handler {
				mcpSrv := mcpserver.NewServer(mcpserver.Options{
					WatchContext:   generation,
					Name:           "agent-diagnostic",
					Version:        version,
					Diag:           svc,
					CodeModeLimits: codemode.Limits{MaxSteps: cfg.MaxSteps, MaxIterations: cfg.MaxIterations, MaxResultItems: cfg.MaxResultItems, MaxDepth: cfg.MaxJSONDepth},
				})

				return transportHandler(generation, cfg, logger, mcpSrv)
			}
			var restricted http.Handler
			if keys.HasLinuxScope() {
				limited := *svc
				limited.LinuxOnly = true
				restricted = makeServer(&limited)
			}
			full := *svc
			return keys.Scoped(makeServer(&full), restricted)
		})
	}
	installKeys(keys)
	mux := http.NewServeMux()
	health := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","read_only":true}`))
	}
	mux.HandleFunc("GET /healthz", health)
	mux.HandleFunc("GET /readyz", health)

	var rootHandler http.Handler = router
	rootHandler = requestDeadline(cfg.RequestTimeout, rootHandler)
	rootHandler = concurrencyLimit(cfg.MaxConcurrentRequests, cfg.MaxConcurrentStreams, rootHandler)
	rootHandler = hostChecker(cfg.AllowedHosts, rootHandler)
	mux.Handle("/", rootHandler)

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      0,
		IdleTimeout:       120 * time.Second,
	}

	if cfg.TLSEnabled() {
		tlsCfg, err := buildTLSConfig(cfg)
		if err != nil {
			logger.Error("TLS configuration failed", "error", err)
			os.Exit(2)
		}
		srv.TLSConfig = tlsCfg
	}

	if err := lockDown(); err != nil {
		logger.Error("cannot enforce read-only sandbox", "error", err)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	reload := make(chan os.Signal, 1)
	signal.Notify(reload, syscall.SIGHUP)
	defer signal.Stop(reload)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-reload:
				updated, e := config.Load()
				if e == nil {
					if next, e := auth.New(updated.Keys); e == nil {
						installKeys(next)
						logger.Info("API keys reloaded")
						continue
					}
				}
				logger.Error("API key reload rejected, previous keys retained")
			}
		}
	}()
	errCh := make(chan error, 1)
	go func() {
		if cfg.TLSEnabled() {
			logger.Info("starting agent-diagnostic MCP server over TLS", "addr", cfg.Addr, "mtls", cfg.MTLSRequired(), "transport", cfg.Transport, "mcp_path", cfg.Path, "sse_path", cfg.SSEPath, "version", version)
			if err := srv.ListenAndServeTLS(cfg.TLSCertFile, cfg.TLSKeyFile); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- err
			}
			return
		}
		logger.Info("starting agent-diagnostic MCP server", "addr", cfg.Addr, "transport", cfg.Transport, "mcp_path", cfg.Path, "sse_path", cfg.SSEPath, "version", version)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	case err := <-errCh:
		logger.Error("server failed", "error", err)
		os.Exit(1)
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("graceful shutdown failed", "error", err)
	}
}

func transportHandler(generation context.Context, cfg *config.Config, logger *slog.Logger, mcpSrv *mcp.Server) http.Handler {
	inner := http.NewServeMux()
	if cfg.Transport == "streamable" || cfg.Transport == "both" {
		opts := &mcp.StreamableHTTPOptions{
			Stateless:                    cfg.Stateless,
			Logger:                       logger,
			SessionTimeout:               cfg.SessionTimeout,
			PropagateRequestCancellation: true,
			StreamKeepAlive:              30 * time.Second,
			DisableLocalhostProtection:   cfg.DisableLocalhostProtect,
			MaxRequestBodyBytes:          cfg.MaxRequestBodyBytes,
		}
		stream := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return mcpSrv }, opts)
		inner.Handle(cfg.Path, generationSessions(generation, mcpSrv, stream))
	}
	if cfg.Transport == "sse" || cfg.Transport == "both" {
		opts := &mcp.SSEOptions{
			DisableLocalhostProtection: cfg.DisableLocalhostProtect,
			MaxRequestBodyBytes:        cfg.MaxRequestBodyBytes,
		}
		inner.Handle(cfg.SSEPath, mcp.NewSSEHandler(func(*http.Request) *mcp.Server { return mcpSrv }, opts))
	}
	return loggingMiddleware(logger, inner)
}

func requestDeadline(timeout time.Duration, next http.Handler) http.Handler {
	if timeout <= 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost || r.Method == http.MethodDelete {
			ctx, cancel := context.WithTimeout(r.Context(), timeout)
			defer cancel()
			rc := &responseTracker{ResponseWriter: w}
			next.ServeHTTP(rc, r.WithContext(ctx))
			if ctx.Err() != nil && !rc.started {
				http.Error(rc, "request timed out", http.StatusServiceUnavailable)
			}
			return
		}
		next.ServeHTTP(w, r)
	})
}

func concurrencyLimit(maxInFlight, maxStreams int, next http.Handler) http.Handler {
	if maxInFlight <= 0 {
		maxInFlight = 1 << 20
	}
	if maxStreams <= 0 {
		maxStreams = 1 << 20
	}
	requestSlots := make(chan struct{}, maxInFlight)
	streamSlots := make(chan struct{}, maxStreams)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Long-lived GET/HEAD (SSE, streamable GET) draw from a separate pool so
		// an idle stream cannot starve POST/DELETE request processing (finding 003).
		isStream := r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions
		sem := requestSlots
		if isStream {
			sem = streamSlots
		}
		select {
		case sem <- struct{}{}:
			defer func() { <-sem }()
			next.ServeHTTP(w, r)
		default:
			w.Header().Set("Retry-After", "1")
			if isStream {
				http.Error(w, "too many in-flight streams", http.StatusTooManyRequests)
			} else {
				http.Error(w, "too many in-flight requests", http.StatusTooManyRequests)
			}
		}
	})
}

type responseTracker struct {
	http.ResponseWriter
	started bool
}

func (r *responseTracker) WriteHeader(code int) {
	r.started = true
	r.ResponseWriter.WriteHeader(code)
}

func (r *responseTracker) Write(b []byte) (int, error) {
	r.started = true
	return r.ResponseWriter.Write(b)
}

func (r *responseTracker) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func hostChecker(allowed []string, next http.Handler) http.Handler {
	if len(allowed) == 0 {
		return next
	}
	for _, h := range allowed {
		if normalizeHost(h) == "*" {
			return next
		}
	}
	allow := map[string]struct{}{}
	for _, h := range allowed {
		allow[normalizeHost(h)] = struct{}{}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := requestHost(r)
		if _, ok := allow[h]; !ok {
			http.Error(w, "host not allowed", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func requestHost(r *http.Request) string {
	if x := r.Header.Get("X-Forwarded-Host"); x != "" {
		return normalizeHost(strings.Split(x, ",")[0])
	}
	return normalizeHost(r.Host)
}

func normalizeHost(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	if h == "" {
		return ""
	}
	if strings.HasPrefix(h, "[") {
		if idx := strings.Index(h, "]"); idx > 0 {
			return h[1:idx]
		}
	}
	if idx := strings.LastIndex(h, ":"); idx > 0 && !strings.Contains(h[idx+1:], ":") {
		h = h[:idx]
	}
	return h
}

func loggingMiddleware(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: 200}
		next.ServeHTTP(rec, r)
		logger.Info("http", "method", r.Method, "status", rec.status, "duration_ms", time.Since(start).Milliseconds(), "key", auth.FingerprintFromContext(r.Context()), "query_len", strconv.Itoa(len(r.URL.RawQuery)))
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// buildTLSConfig assembles a server TLS configuration. When a client CA file
// is set, the server requires and verifies client certificates (mTLS).
func buildTLSConfig(cfg *config.Config) (*tls.Config, error) {
	tlsCfg := &tls.Config{MinVersion: parseTLSVersion(cfg.TLSMinVersion)}
	if cfg.TLSClientCAFile != "" {
		caPEM, err := os.ReadFile(cfg.TLSClientCAFile)
		if err != nil {
			return nil, fmt.Errorf("read client CA %q: %w", cfg.TLSClientCAFile, err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(caPEM) {
			return nil, fmt.Errorf("no valid certificates in client CA %q", cfg.TLSClientCAFile)
		}
		tlsCfg.ClientCAs = pool
		tlsCfg.ClientAuth = tls.RequireAndVerifyClientCert
	}
	return tlsCfg, nil
}

func parseTLSVersion(v string) uint16 {
	switch v {
	case "1.3":
		return tls.VersionTLS13
	default:
		return tls.VersionTLS12
	}
}
