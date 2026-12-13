package diag

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAdvanced(t *testing.T) {
	s, root := newTestService(t)
	s.runtimeState = newRuntimeState()
	for p, v := range map[string]string{
		"proc/vmstat": "oom_kill 4", "proc/self/stat": "1 (x) R 0", "proc/1/stat": "1 (token=hidden) D 0", "proc/2/stat": "2 (z) Z 0",
		"proc/sys/net/netfilter/nf_conntrack_count": "99", "proc/sys/net/netfilter/nf_conntrack_max": "100",
		"proc/sys/kernel/tainted": "0", "proc/sys/kernel/random/entropy_avail": "123",
		"proc/buddyinfo": "Node 0, zone Normal 4 2 0", "proc/net/dev": "eth0: 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16",
		"proc/diskstats": "8 0 sda 2 0 4 16 1 0 1 6 0 0 0", "sys/fs/ext4/sda1/errors_count": "4", "sys/fs/cgroup/cpu/cpu.stat": "nr_throttled 4\nthrottled_time 28000",
	} {
		writeFile(t, filepath.Join(root, p), v)
	}
	if len(s.advanced("")) != 11 || s.conntrack()["used_percent"] != float64(99) || s.throttling()["throttled_usec"] != uint64(28) || s.latency()["disks"].([]result)[0]["read_ms"] != float64(8) {
		t.Fatal(s.advanced(""))
	}
	for _, name := range []string{"get_blocked_processes", "get_zombie_processes"} {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		v, e := s.Call(ctx, name, nil)
		cancel()
		if e != nil || v.(result)["count"] != 1 {
			t.Fatal(name, v, e)
		}
		b, _ := json.Marshal(v)
		if strings.Contains(string(b), "hidden") {
			t.Fatal("leak")
		}
	}
	s.history = &ring{next: 2, count: 2}
	s.history.points[0] = point{Time: time.Now().Unix() - 10, OOMPlusOne: 2}
	if s.oomEvents()["oom_kills_delta"] != uint64(3) {
		t.Fatal(s.oomEvents())
	}
	h, _ := s.health(context.Background())
	if h.(result)["status"] != "critical" || len(h.(result)["issues"].([]result)) < 2 {
		t.Fatal(h)
	}
}

func TestScopeAllModes(t *testing.T) {
	s, root := newTestService(t)
	s.runtimeState = newRuntimeState()
	writeFile(t, filepath.Join(root, "sys/fs/cgroup/docker", strings.Repeat("a", 64), "memory.current"), "3")
	key := "get_container_resources"
	if !slices.Contains(s.Tools(), key) {
		t.Fatal("fixture")
	}
	s.LinuxOnly = true
	if slices.Contains(s.Tools(), key) {
		t.Fatal("discovery")
	}
	ctx := context.Background()
	if _, e := s.Call(ctx, key, nil); e == nil {
		t.Fatal("direct")
	}
	s.Compact = true
	if _, e := s.Call(ctx, "get_metrics", result{"name": key}); e == nil {
		t.Fatal("compact")
	}
	if _, e := s.Call(ctx, "code_mode", result{"steps": []any{result{"call": key}}}); e == nil {
		t.Fatal("code mode")
	}
	for _, metric := range []string{"get_health_summary", "get_agent_status", "get_capabilities"} {
		v, e := s.Call(ctx, "get_metrics", result{"name": metric})
		b, _ := json.Marshal(v)
		if e != nil || strings.Contains(string(b), "docker") {
			t.Fatal(metric, e, string(b))
		}
	}
}
func TestCacheCoalesces(t *testing.T) {
	r := newRuntimeState()
	var calls atomic.Int32
	fn := func() (any, error) { calls.Add(1); return 1, nil }
	var group sync.WaitGroup
	for range 32 {
		group.Go(func() { _, _ = r.fetch(context.Background(), "test", time.Hour, fn) })
	}
	group.Wait()
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
	r.values["test"] = cacheEntry{}
	_, _ = r.fetch(context.Background(), "test", time.Hour, fn)
	if calls.Load() != 2 {
		t.Fatal("expiry")
	}
}
func BenchmarkMemory(b *testing.B) {
	for _, name := range []string{"direct", "cached"} {
		b.Run(name, func(b *testing.B) {
			s := DefaultService(0)
			b.ReportAllocs()
			for b.Loop() {
				if name == "direct" {
					_, _ = s.Memory(context.Background())
				} else {
					_, _ = s.Call(context.Background(), "get_memory", nil)
				}
			}
		})
	}
}
func FuzzMetrics(f *testing.F) {
	f.Add("8 0 sda 2 0 4 16 1 0 1 6 0 0 0")
	f.Fuzz(func(t *testing.T, data string) {
		if len(data) > 16384 {
			return
		}
		groupCounters(result{}, "", func(string) string { return data })
		ioTotals(result{}, data)
		parseOSRelease(data)
	})
}
