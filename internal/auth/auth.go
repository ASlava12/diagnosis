// Package auth implements API-key authentication for the read-only diagnostic MCP server.
package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"golang.org/x/time/rate"
)

type ctxKey int

const fingerprintKey ctxKey = iota

// Store holds non-reversible representations of accepted API keys.
type Store struct {
	entries []entry
	linux   map[string]bool
}

type entry struct {
	id   string
	hash []byte
}

// New builds a store from raw or "sha256:<hex>" key strings.
func New(keys []string) (*Store, error) {
	s := &Store{linux: map[string]bool{}}
	for _, raw := range keys {
		key := strings.TrimSpace(raw)
		if key == "" || strings.HasPrefix(key, "#") {
			continue
		}
		limited := strings.HasPrefix(key, "linux:")
		if limited {
			key = strings.TrimSpace(strings.TrimPrefix(key, "linux:"))
			if !strings.HasPrefix(key, "sha256:") {
				return nil, errors.New("linux scope requires sha256")
			}
		}
		lower := strings.ToLower(key)
		if strings.HasPrefix(lower, "sha256:") {
			hashStr := strings.TrimSpace(key[len("sha256:"):])
			hashStr = strings.ReplaceAll(hashStr, " ", "")
			hashBytes, err := hex.DecodeString(hashStr)
			if err != nil {
				return nil, fmt.Errorf("invalid sha256 key %q: %w", redact(key), err)
			}
			if len(hashBytes) != sha256.Size {
				return nil, fmt.Errorf("invalid sha256 key %q: expected %d bytes, got %d", redact(key), sha256.Size, len(hashBytes))
			}
			id := hex.EncodeToString(hashBytes)
			if _, ok := s.linux[id]; ok {
				return nil, errors.New("duplicate key")
			}
			s.linux[id] = limited
			s.entries = append(s.entries, entry{
				id:   id,
				hash: hashBytes,
			})
			continue
		}
		sum := sha256.Sum256([]byte(key))
		id := hex.EncodeToString(sum[:])
		if _, ok := s.linux[id]; ok {
			return nil, errors.New("duplicate key")
		}
		s.linux[id] = false
		s.entries = append(s.entries, entry{
			id:   id,
			hash: sum[:],
		})
	}
	if len(s.entries) == 0 {
		return nil, errors.New("no API keys configured")
	}
	return s, nil
}

// HasKey reports whether a key is configured.
func (s *Store) HasKey(key string) bool {
	if s == nil {
		return false
	}
	return s.verify(key) != ""
}

func (s *Store) verify(key string) string {
	if strings.TrimSpace(key) == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(key))
	for _, e := range s.entries {
		if subtle.ConstantTimeCompare(sum[:], e.hash) == 1 {
			return e.id
		}
	}
	return ""
}

// Authenticate extracts the key from Authorization Bearer or X-API-Key.
func (s *Store) Authenticate(r *http.Request) (string, error) {
	id, err := s.credential(r)
	if err != nil {
		return "", err
	}
	return "sha256:" + id[:8], nil
}
func (s *Store) credential(r *http.Request) (string, error) {
	if s == nil {
		return "", errors.New("no API keys configured")
	}
	var candidates []string
	if v := r.Header.Get("Authorization"); v != "" {
		parts := strings.SplitN(v, " ", 2)
		if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
			candidates = append(candidates, strings.TrimSpace(parts[1]))
		}
	}
	if v := r.Header.Get("X-API-Key"); v != "" {
		candidates = append(candidates, strings.TrimSpace(v))
	}
	for _, c := range candidates {
		if id := s.verify(c); id != "" {
			return id, nil
		}
	}
	return "", errors.New("unauthorized")
}

// Middleware returns require-auth for protected MCP endpoints.
func (s *Store) HasLinuxScope() bool {
	for _, v := range s.linux {
		if v {
			return true
		}
	}
	return false
}
func (s *Store) Middleware(next http.Handler) http.Handler { return s.Scoped(next, nil) }
func (s *Store) Scoped(next, linux http.Handler) http.Handler {
	slots := map[string]chan struct{}{}
	// Allocate buckets only for configured keys. Untrusted requests never grow this map.
	buckets := make(map[string]*rate.Limiter, len(s.entries))
	for _, e := range s.entries {
		slots[e.id] = make(chan struct{}, 8)
		buckets[e.id] = rate.NewLimiter(10, 40)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, err := s.credential(r)
		if err != nil {
			w.Header().Set("WWW-Authenticate", "Bearer realm=\"agent-diagnostic\"")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if !buckets[id].Allow() {
			w.Header().Set("Retry-After", "1")
			http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		if r.Method == http.MethodPost {
			select {
			case slots[id] <- struct{}{}:
				defer func() { <-slots[id] }()
			default:
				w.Header().Set("Retry-After", "1")
				http.Error(w, "key busy", 429)
				return
			}
		}
		target := next
		if s.linux[id] {
			target = linux
		}
		if target == nil {
			http.Error(w, "forbidden", 403)
			return
		}
		target.ServeHTTP(w, r.WithContext(ContextFromFingerprint(r.Context(), "sha256:"+id[:8])))
	})
}

// ContextFromFingerprint stores a non-secret key identifier in context.
func ContextFromFingerprint(ctx context.Context, fingerprint string) context.Context {
	return context.WithValue(ctx, fingerprintKey, fingerprint)
}

// FingerprintFromContext returns a non-secret key identifier when known.
func FingerprintFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(fingerprintKey).(string); ok {
		return v
	}
	return ""
}

// HashKey returns the canonical hashed representation for storage.
func HashKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func redact(s string) string {
	if len(s) <= 16 {
		return "***"
	}
	return s[:8] + "***"
}
