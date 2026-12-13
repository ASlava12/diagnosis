package diag

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"unsafe"
)

func TestFixedLinuxMetricsAndHealth(t *testing.T) {
	s, root := newTestService(t)
	files := map[string]string{
		"proc/pressure/io":    "some avg10=1.00 avg60=25.50 avg300=0 total=50",
		"proc/net/snmp":       "Tcp: InSegs RetransSegs\nTcp: 100 2",
		"proc/net/sockstat":   "TCP: inuse 3 orphan 0 tw 2",
		"proc/vmstat":         "pswpout 42\noom_kill 4",
		"proc/sys/fs/file-nr": "22 0 456",
		"proc/mdstat":         "md0 : active raid1 sda1[0] sdb1[1]\n 244 blocks [2/1] [U_]",
		"proc/interrupts":     " CPU0 CPU1\n 4: 5 6 ignored",
		"proc/softirqs":       " CPU0 CPU1\n TIMER: 10 5",
		"sys/devices/system/cpu/cpufreq/policy0/scaling_cur_freq": "2200000",
	}
	for path, data := range files {
		writeFile(t, filepath.Join(root, path), data)
	}
	if len(s.linuxTools("")) != 9 || s.tcpStats()["RetransSegs"] != uint64(2) || s.interrupts("softirqs")["by_irq"].(map[string]uint64)["TIMER"] != 15 {
		t.Fatal("missing counters")
	}
	data, err := s.Call(context.Background(), "get_health_summary", nil)
	if err != nil {
		t.Fatal(err)
	}
	checks := data.(result)["checks"].(map[string]string)
	if checks["raid"] != "critical" || checks["pressure"] != "warning" || checks["memory"] != "unknown" || data.(result)["status"] != "critical" {
		t.Fatal(data)
	}
}

func TestCompactAndRing(t *testing.T) {
	s, root := newTestService(t)
	s.Compact = true
	ctx := context.Background()
	if len(s.Tools()) != 4 {
		t.Fatal(s.Tools())
	}
	writeFile(t, filepath.Join(root, "proc", "loadavg"), "2.2 1 1")
	writeFile(t, filepath.Join(root, "proc", "stat"), "cpu 1 0 0 5 0")
	s.history = &ring{}
	if unsafe.Sizeof(*s.history) > 32<<10 {
		t.Fatal("ring exceeds 32 KiB")
	}
	for range 361 {
		s.sample()
	}
	if len(s.Tools()) != 5 {
		t.Fatal(s.Tools())
	}
	data, err := s.Call(ctx, "get_metrics_history", result{"limit": 1000})
	if err != nil || data.(result)["count"] != 360 || data.(result)["peak_load1"] != 2.2 {
		t.Fatal(err)
	}
	names, err := s.Call(ctx, "discover_metrics", nil)
	if err != nil || !slices.Contains(names.(result)["metrics"].([]string), "get_memory") {
		t.Fatal(names)
	}
	if _, err = s.Call(ctx, "get_metrics", result{"name": "get_memory"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"read_proc", "code_mode", "get_metrics", "get_cpu_usage"} {
		if _, err = s.Call(ctx, "get_metrics", result{"name": name}); err == nil {
			t.Fatal(name)
		}
	}
}
