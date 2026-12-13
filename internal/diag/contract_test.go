package diag

import (
	"encoding/json"
	"slices"
	"testing"
)

// Optional sources vary by host. Pin the minimum API and test the JSON shapes
// after marshaling so native numbers and typed slices match what clients see.
func TestV1Diagnostics(t *testing.T) {
	core := []string{"code_mode", "diagnose_host", "get_agent_status", "get_capabilities", "get_cpu_info", "get_disk_inodes", "get_disk_usage", "get_health_summary", "get_interfaces", "get_load", "get_memory", "get_network_summary", "get_sysctl", "get_system_info", "get_temperatures", "get_uptime", "list_disks", "list_filesystems", "list_processes", "list_tools"}
	scenarios := []string{"general_check", "slow_server", "high_cpu", "memory_pressure", "disk_full", "disk_latency", "network_degradation", "hardware_health", "container_problems"}
	for _, compact := range []bool{false, true} {
		for _, linux := range []bool{false, true} {
			s, _ := newTestService(t)
			s.Compact = compact
			s.LinuxOnly = linux
			available := s.Tools()
			if compact {
				if !slices.Equal(available, []string{"code_mode", "discover_metrics", "get_health_summary", "get_metrics"}) {
					t.Fatal(available)
				}
				catalog, err := s.Call(t.Context(), "discover_metrics", nil)
				if err != nil {
					t.Fatal(err)
				}
				available = catalog.(result)["metrics"].([]string)
			}
			for _, name := range core {
				if compact && (name == "list_tools" || name == "code_mode") {
					continue
				}
				if !slices.Contains(available, name) {
					t.Fatalf("missing core metric %s", name)
				}
			}
			call := func(name string, args result) result {
				t.Helper()
				if compact && name != "get_health_summary" {
					if args == nil {
						args = result{}
					}
					name, args = "get_metrics", result{"name": name, "args": args}
				}
				value, err := s.Call(t.Context(), name, args)
				if err != nil {
					t.Fatal(err)
				}
				data, err := json.Marshal(value)
				if err != nil {
					t.Fatal(err)
				}
				var out result
				if err = json.Unmarshal(data, &out); err != nil {
					t.Fatal(err)
				}
				return out
			}
			health := call("get_health_summary", nil)
			if _, ok := health["checks"].(result); !ok {
				t.Fatal(health)
			}
			if _, ok := health["issues"].([]any); !ok {
				t.Fatal(health)
			}
			status := call("get_agent_status", nil)
			if (status["mode"] == "compact") != compact {
				t.Fatal(status)
			}
			collectors := status["collectors"].(result)
			if _, ok := collectors["docker"]; ok == linux {
				t.Fatal(collectors)
			}
			for _, name := range scenarios {
				want := !(linux && name == "container_problems")
				if slices.Contains(s.Scenarios(), name) != want {
					t.Fatal(name)
				}
				if !want {
					continue
				}
				report := call("diagnose_host", result{"scenario": name, "only_problems": true})
				if report["scenario"] != name || report["checks"] != nil || report["evidence"] != nil {
					t.Fatal(report)
				}
				if _, ok := report["issue_count"].(float64); !ok {
					t.Fatal(report)
				}
				if _, ok := report["issues"].([]any); !ok {
					t.Fatal(report)
				}
				switch report["status"] {
				case "unknown", "partial", "ok", "warning", "critical":
				default:
					t.Fatal(report)
				}
			}
		}
	}
}
