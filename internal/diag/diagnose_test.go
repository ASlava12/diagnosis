package diag

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestScenarioIsolation(t *testing.T) {
	s, root := newTestService(t)
	for name, value := range map[string]string{
		"stat":            "cpu  1 2 3\ncpu0 1 2 3\ncpu1 4 5 6\nintr 3",
		"loadavg":         "1.0 3.0 2.0 2/8 15",
		"pressure/cpu":    "some avg60=2",
		"pressure/memory": "some avg60=45",
		"meminfo":         "MemTotal: 100 kB\nMemAvailable: 1 kB\n",
	} {
		writeFile(t, filepath.Join(root, "proc", name), value)
	}
	for _, name := range s.Scenarios() {
		for _, detail := range []string{"summary", "normal", "detailed"} {
			raw, err := s.Call(t.Context(), "diagnose_host", result{"scenario": name, "detail": detail, "limit": 1})
			if err != nil {
				t.Fatal(name, err)
			}
			out := raw.(result)
			if len(out["issues"].([]result)) > 1 || out["scenario"] != name {
				t.Fatal(out)
			}
			if name == "high_cpu" && (out["status"] != "warning" || out["issue_count"] != 1) {
				t.Fatal(out)
			}
			if name == "memory_pressure" && (out["status"] != "critical" || out["issue_count"] != 2 || out["truncated"] != true) {
				t.Fatal(out)
			}
			if detail == "summary" && (out["checks"] != nil || out["evidence"] != nil) {
				t.Fatal(out)
			}
		}
	}
	s.LinuxOnly = true
	if slices.Contains(s.Scenarios(), "container_problems") {
		t.Fatal("scope")
	}
	for _, args := range []result{{"scenario": "container_problems"}, {"scenario": "other"}, {"limit": 1.5}, {"limit": 0}, {"limit": 51}, {"only_problems": "true"}, {"detail": "raw"}, {"extra": true}} {
		if _, err := s.diagnose(t.Context(), args); err == nil {
			t.Fatal(args)
		}
	}
	s.Compact = true
	raw, err := s.Call(t.Context(), "get_metrics", result{"name": "diagnose_host", "args": result{"only_problems": true}})
	if err != nil || raw.(result)["evidence"] != nil || raw.(result)["checks"] != nil {
		t.Fatal(raw, err)
	}
}
