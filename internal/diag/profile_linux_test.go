package diag

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Profile real Linux pseudo-filesystems without starting a network listener.
func BenchmarkDiagnostics(b *testing.B) {
	for _, tc := range []struct {
		name string
		args result
	}{
		{"get_health_summary", nil},
		{"diagnose_host", result{"scenario": "high_cpu", "detail": "detailed", "limit": 5}},
		{"get_agent_status", nil},
		{"list_processes", result{"sample_ms": 0}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			s := DefaultService(0)
			b.ReportAllocs()
			for b.Loop() {
				if _, err := s.Call(b.Context(), tc.name, tc.args); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// Use the same synthetic entries across runs, independent of host PID count.
func BenchmarkProcessScan1000(b *testing.B) {
	s := DefaultService(0)
	root := b.TempDir()
	s.BaseProc = root
	s.BaseEtc = root
	s.FS = NewSafeFS(root)
	write := func(path, data string) {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			b.Fatal(err)
		}
	}
	write(filepath.Join(root, "passwd"), "worker:x:42:42::/:/bin/false\n")
	write(filepath.Join(root, "uptime"), "1200.00 600.00\n")
	for i := 1; i <= 1000; i++ {
		dir := filepath.Join(root, strconv.Itoa(i))
		if err := os.Mkdir(dir, 0700); err != nil {
			b.Fatal(err)
		}
		write(filepath.Join(dir, "stat"), strconv.Itoa(i)+" (worker) S 0 1 1 0 -1 4194304 10 0 0 0 1 1 0 0 0 0 1 0 1 1000 32"+strings.Repeat(" 0", 28)+"\n")
		write(filepath.Join(dir, "status"), "Name:\tworker\nUid:\t42\t42\t42\t42\nThreads:\t1\nVmRSS:\t128 kB\n")
	}
	args := result{"limit": 5, "sample_ms": 0}
	b.ReportAllocs()
	for b.Loop() {
		out, err := s.Call(b.Context(), "list_processes", args)
		if err != nil || out.(result)["scanned"] != 1000 {
			b.Fatal("incomplete scan", err)
		}
	}
}
