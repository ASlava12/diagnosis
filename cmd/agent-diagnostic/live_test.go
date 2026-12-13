package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ASlava12/diagnosis/internal/diag"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const smokeEndpoint = "http://127.0.0.1:18443/mcp"

type bearer string

func (b bearer) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

// TestLiveAgent is opt-in. The endpoint is fixed to a local SSH tunnel.
// Do not log credentials or the contents of diagnostic responses.
func TestLiveAgent(t *testing.T) {
	file := os.Getenv("DIAG_SMOKE_KEY_FILE")
	if file == "" {
		t.Skip("no live agent requested")
	}
	key, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", smokeEndpoint, nil)
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("unauthenticated status %d", resp.StatusCode)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "diagnosis-smoke", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: smokeEndpoint, HTTPClient: &http.Client{
		Transport:     bearer(strings.TrimSpace(string(key))),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	required := (&diag.Service{}).Tools()
	optional := []string{"get_disk_smart", "get_hardware_sensors", "get_disk_io", "get_cpu_usage", "get_vm_activity", "get_numa_stats", "get_cpu_topology", "get_disk_geometry"}
	known := append(slices.Clone(optional), "list_failed_services", "get_service_status", "get_service_resources", "get_service_restarts", "list_containers", "get_container_resources", "get_gpu_amd", "get_gpu_nvidia", "get_zfs_pools", "get_dmi_memory", "get_pci_inventory", "get_clock_sync", "get_network_drivers", "get_md_details", "get_ipmi_sensors", "get_cpu_power", "get_metrics_history", "get_pressure", "get_cpu_frequency", "get_raid_status", "get_interrupts", "get_softirqs", "get_socket_summary", "get_tcp_stats", "get_file_limits", "get_swap_stats", "get_oom_events", "get_blocked_processes", "get_zombie_processes", "get_cpu_throttling", "get_memory_fragmentation", "get_network_errors", "get_conntrack_usage", "get_disk_latency", "get_filesystem_errors", "get_virtualization", "get_cpu_steal", "get_hugepages", "get_balloon_memory", "get_numa_balance", "get_disk_queue", "get_raid_rebuild", "get_inode_exhaustion", "get_bonding_status", "get_bridge_status", "get_tcp_retransmissions", "get_network_saturation", "get_socket_pressure", "get_multipath_status", "get_btrfs_status", "get_lvm_status", "get_zfs_health", "get_container_health", "get_container_processes", "get_kernel_taint", "get_entropy", "get_time_drift")
	if os.Getenv("DIAG_SMOKE_COMPACT") == "1" {
		required = []string{"code_mode", "get_health_summary", "get_metrics", "discover_metrics", "get_metrics_history"}
		known = nil
	}
	found := map[string]bool{}
	for _, tool := range tools.Tools {
		time.Sleep(100 * time.Millisecond) // Respect the production per-key request budget.
		if found[tool.Name] || (!slices.Contains(required, tool.Name) && !slices.Contains(known, tool.Name)) || tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Fatal("unexpected tool", tool.Name)
		}
		found[tool.Name] = true
		t.Run(tool.Name, func(t *testing.T) {
			args := map[string]any{}
			switch tool.Name {
			case "get_metrics":
				args["name"] = "get_memory"
			case "code_mode":
				args["steps"] = []any{map[string]any{"call": "get_memory"}}
			case "list_processes":
				args["limit"] = 2
				args["sample_ms"] = 0
			}
			res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool.Name, Arguments: args})
			if err != nil {
				t.Fatal(err)
			}
			if res.IsError {
				t.Fatal("tool failed")
			}
			m, ok := res.StructuredContent.(map[string]any)
			if !ok || len(m) == 0 {
				t.Fatal("missing result")
			}
			field := map[string]string{"get_memory": "total_bytes", "get_uptime": "uptime_seconds", "code_mode": "total_bytes", "get_cpu_info": "logical_processors", "get_interfaces": "count", "list_processes": "count", "list_filesystems": "mount_count", "get_sysctl": "count"}[tool.Name]
			if field != "" {
				number, _ := m[field].(json.Number)
				if n, err := number.Float64(); err != nil || n <= 0 {
					t.Errorf("missing positive %s (%T)", field, m[field])
				}
			}
			if slices.Contains(optional, tool.Name) && m["stale"] != false {
				t.Fatal("stale optional tool")
			}
			if tool.Name == "get_capabilities" {
				if m["Seccomp"] != "2" || m["NoNewPrivs"] != "1" || m["sandbox"] != "tsync" {
					t.Errorf("unexpected isolation: seccomp=%v nnp=%v sandbox=%v", m["Seccomp"], m["NoNewPrivs"], m["sandbox"])
				}
				t.Logf("init=%v cgroup=%v sandbox=%v", m["init"], m["cgroup"], m["sandbox"])
			}
			if tool.Name == "list_tools" {
				names, _ := m["tools"].([]any)
				if len(names) != len(tools.Tools) {
					t.Fatal("inconsistent discovery")
				}
				for i, x := range names {
					if x != tools.Tools[i].Name {
						t.Fatal("inconsistent tool names")
					}
				}
			}
			if tool.Name == "get_disk_usage" {
				rows, _ := m["filesystems"].([]any)
				if len(rows) == 0 {
					t.Fatal("no supported mount detected")
				}
			}
		})
	}
	if os.Getenv("DIAG_SMOKE_ALL") == "1" {
		required = append(required, optional...)
	}
	for _, name := range required {
		if !found[name] {
			t.Errorf("missing %s", name)
		}
	}
	if dev := os.Getenv("DIAG_SMOKE_DEVICE"); dev != "" {
		for _, name := range []string{"get_disk_smart", "get_hardware_sensors", "code_mode"} {
			args := map[string]any{"device": dev}
			if name == "code_mode" {
				args = map[string]any{"steps": []any{map[string]any{"call": "get_disk_smart", "args": args}}}
			}
			if name == "get_hardware_sensors" {
				args = map[string]any{}
			}
			res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
			if err != nil || res.IsError {
				t.Fatalf("hardware request failed for %s", name)
			}
			m, ok := res.StructuredContent.(map[string]any)
			if !ok || m["stale"] != false || m["available"] != true {
				t.Fatalf("expected fresh %s data", name)
			}
			if name != "get_hardware_sensors" && (m["device"] != dev || m["health"] == nil || m["serial_number"] != nil) {
				t.Fatal("invalid SMART reply")
			}
		}
	}
	for _, name := range []string{"read_proc", "code_mode"} {
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "code_mode", Arguments: map[string]any{"steps": []any{map[string]any{"call": name}}}})
		if err != nil || !res.IsError {
			t.Errorf("expected refusal for %s", name)
		}
	}
}
