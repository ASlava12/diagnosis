package diag

import (
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ASlava12/diagnosis/internal/snapshot"
	"golang.org/x/sync/singleflight"
)

type cacheEntry struct {
	value any
	until time.Time
}
type runtimeState struct {
	start  time.Time
	active atomic.Int64
	mu     sync.Mutex
	values map[string]cacheEntry
	flight singleflight.Group
}

func newRuntimeState() *runtimeState {
	return &runtimeState{start: time.Now(), values: map[string]cacheEntry{}}
}

// Keys are fixed diagnostic names only. Never retain client arguments or
// utility results, whose availability must be checked on every invocation.
var ttl = map[string]time.Duration{
	"get_blocked_processes": 2 * time.Second, "get_zombie_processes": 2 * time.Second,
	"get_memory": time.Second, "get_load": time.Second, "get_cpu_info": time.Second,
	"list_processes": 2 * time.Second, "get_interfaces": 2 * time.Second, "get_network_summary": 2 * time.Second,
	"list_filesystems": 5 * time.Second, "get_disk_usage": 5 * time.Second, "get_disk_inodes": 5 * time.Second,
	"list_disks": 10 * time.Minute, "get_system_info": time.Hour,
}

func (s *Service) cached(ctx context.Context, name string, args result, fn handler) (any, error) {
	d := ttl[name]
	if d == 0 || len(args) > 0 || s.runtimeState == nil {
		return fn(ctx, args)
	}
	return s.runtimeState.fetch(ctx, name, d, func() (any, error) { return fn(ctx, nil) })
}
func (r *runtimeState) fetch(ctx context.Context, key string, d time.Duration, fn func() (any, error)) (any, error) {
	read := func() (any, bool) {
		r.mu.Lock()
		defer r.mu.Unlock()
		v, ok := r.values[key]
		return v.value, ok && time.Now().Before(v.until)
	}
	if v, ok := read(); ok {
		return v, nil
	}
	ch := r.flight.DoChan(key, func() (any, error) {
		if v, ok := read(); ok {
			return v, nil
		}
		v, err := fn()
		if err == nil && ctx.Err() == nil {
			if b, e := json.Marshal(v); e == nil && len(b) <= 256<<10 {
				r.mu.Lock()
				r.values[key] = cacheEntry{v, time.Now().Add(d)}
				r.mu.Unlock()
			}
		}
		return v, err
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-ch:
		return res.Val, res.Err
	}
}
func (s *Service) cachedGroups() []result {
	if s.runtimeState == nil {
		return s.dockerGroups()
	}
	v, _ := s.runtimeState.fetch(context.Background(), "docker", 3*time.Second, func() (any, error) { return s.dockerGroups(), nil })
	return v.([]result)
}

func (s *Service) agentStatus(ctx context.Context) (any, error) {
	mode := "full"
	if s.Compact {
		mode = "compact"
	}
	out := result{"version": s.Version, "mode": mode, "goroutines": runtime.NumGoroutine()}
	if r := s.runtimeState; r != nil {
		out["uptime_seconds"] = int64(time.Since(r.start).Seconds())
		out["active_requests"] = r.active.Load()
	}
	isolation := s.isolation()
	for _, line := range strings.Split(s.proc("self/status"), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			out["memory_rss_bytes"] = parseFirstUint(line[6:]) * 1024
		}
	}
	out["sandbox"] = isolation
	collectors := result{}
	sources := map[string]string{"smart": s.SnapshotFile, "status": snapshot.StatusFile}
	if !s.LinuxOnly {
		sources["docker"] = snapshot.DockerFile
	}
	for key, path := range sources {
		state := result{"status": "unavailable"}
		if s.FS != nil && path != "" {
			if b, e := s.FS.ReadFileLimited(path, snapshot.MaxBytes+1); e == nil {
				var meta struct {
					Time time.Time `json:"collected_at"`
				}
				state["status"] = "invalid"
				if len(b) <= snapshot.MaxBytes && json.Unmarshal(b, &meta) == nil && !meta.Time.IsZero() && !meta.Time.After(time.Now()) {
					age := time.Since(meta.Time)
					state["age_seconds"] = int64(age.Seconds())
					limit := 5 * time.Minute
					if key == "smart" {
						limit = snapshot.MaxAge
					}
					if age > limit {
						state["status"] = "stale"
					} else if key == "smart" {
						if _, e := snapshot.Decode(b, time.Now()); e == nil {
							state["status"] = "healthy"
						}
					} else if !s.status(path).Time.IsZero() {
						state["status"] = "healthy"
					}
				}
			}
		}
		collectors[key] = state
	}
	out["collectors"] = collectors
	return out, ctx.Err()
}

func safeLabel(v string) string {
	lower := strings.ToLower(v)
	if strings.ContainsAny(v, "/\\=\r\n\t") || len(v) > 96 {
		return "[redacted]"
	}
	for _, word := range []string{"password", "passwd", "token", "secret", "api_key", "api-key", "bearer ", "ghp_", "private_key", "sk-"} {
		if strings.Contains(lower, word) {
			return "[redacted]"
		}
	}
	return v
}
