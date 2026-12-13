package diag

import (
	"context"
	"testing"
)

func TestClosedToolArguments(t *testing.T) {
	ctx := context.Background()
	for _, compact := range []bool{false, true} {
		s := &Service{Compact: compact}
		for _, tc := range []struct {
			name string
			args result
		}{
			{"list_tools", result{"extra": true}},
			{"get_agent_status", result{"command": "ignored"}},
			{"list_processes", result{"sample_ms": 0.1}},
			{"list_processes", result{"limit": "5"}},
			{"get_sysctl", result{"name": true}},
			{"get_disk_usage", result{"mount": []string{"/"}}},
			{"get_health_summary", result{"detail": "verbose"}},
			{"diagnose_host", result{"limit": 51}},
		} {
			name, args := tc.name, tc.args
			if compact {
				name, args = "get_metrics", result{"name": name, "args": args}
			}
			if _, err := s.Call(ctx, name, args); err == nil {
				t.Errorf("compact=%v accepted %s %v", compact, tc.name, tc.args)
			}
			if _, err := (metricCaller{s}).Call(ctx, tc.name, tc.args); err == nil {
				t.Errorf("code mode accepted %s %v", tc.name, tc.args)
			}
		}
	}
}

func TestSchemaScopeAndDiscovery(t *testing.T) {
	s := &Service{Compact: true}
	if err := s.validateInput("diagnose_host", result{"scenario": "container_problems"}); err != nil {
		t.Fatal(err)
	}
	s.LinuxOnly = true
	if err := s.validateInput("diagnose_host", result{"scenario": "container_problems"}); err == nil {
		t.Fatal("exposed container scenario")
	}
	for _, args := range []result{nil, {}, {"name": 0}, {"name": "get_load", "args": nil}, {"name": "get_load", "extra": false}} {
		if _, err := s.Call(context.Background(), "get_metrics", args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	if _, err := s.Call(context.Background(), "discover_metrics", result{"extra": "x"}); err == nil {
		t.Fatal("accepted extra argument")
	}
	if err := s.validateInput("list_processes", result{"limit": float64(3), "where": result{"name": "worker"}}); err != nil {
		t.Fatal(err)
	}
}
