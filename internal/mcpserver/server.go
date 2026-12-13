// Package mcpserver wires diagnostic services into an MCP server.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ASlava12/diagnosis/internal/auth"
	"github.com/ASlava12/diagnosis/internal/codemode"
	"github.com/ASlava12/diagnosis/internal/diag"
	"github.com/ASlava12/diagnosis/internal/limitjson"
)

// Options configures the MCP server.
type Options struct {
	WatchContext   context.Context
	Name           string
	Version        string
	Diag           *diag.Service
	CodeModeLimits codemode.Limits
}

// NewServer creates an MCP server with read-only diagnostic tools.
func NewServer(opts Options) *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{Name: opts.Name, Version: opts.Version}, nil)
	opts.Diag.ConfigureCodeModeLimits(opts.CodeModeLimits)
	var mu sync.Mutex
	var registered []string
	refresh := func() {
		mu.Lock()
		defer mu.Unlock()
		names := opts.Diag.Tools()
		for _, old := range registered {
			if !slices.Contains(names, old) {
				srv.RemoveTools(old)
			}
		}
		for _, name := range names {
			if slices.Contains(registered, name) {
				continue
			}
			schema := opts.Diag.InputSchema(name)
			srv.AddTool(&mcp.Tool{Name: name, Description: descriptions[name], InputSchema: schema, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, toolHandler(opts.Diag.Limits.MaxOutputBytes, func(ctx context.Context, args map[string]any) (any, error) {
				start := time.Now()
				out, err := opts.Diag.Call(ctx, name, args)
				slog.InfoContext(ctx, "diagnostic", "tool", name, "key", auth.FingerprintFromContext(ctx), "duration_ms", time.Since(start).Milliseconds(), "success", err == nil)
				return out, err
			}))
		}
		registered = names
	}
	refresh()
	// Reconcile discovery at request time, and notify connected clients of
	// changes even when they are idle. Service.Call rechecks each invocation.
	srv.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == "tools/list" {
				refresh()
			}
			return next(ctx, method, req)
		}
	})
	if ctx := opts.WatchContext; ctx != nil {
		go func() {
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					refresh()
				}
			}
		}()
	}
	return srv
}

var descriptions = map[string]string{
	"get_oom_events":           "Kernel OOM kill count and recent delta when history is available.",
	"get_blocked_processes":    "Processes in uninterruptible sleep.",
	"get_zombie_processes":     "Exited processes awaiting reaping.",
	"get_cpu_throttling":       "Visible root cgroup CPU throttling counters.",
	"get_memory_fragmentation": "Free buddy allocator blocks by NUMA zone and order.",
	"get_network_errors":       "Aggregate drops, errors and TCP retransmissions.",
	"get_conntrack_usage":      "Connection tracking capacity and usage.",
	"get_disk_latency":         "Mean read and write completion time since device creation.",
	"get_filesystem_errors":    "Available ext4 error counts.",
	"get_virtualization":       "Guest indicators from DMI, hypervisor or CPU flags.",
	"get_cpu_steal":            "Aggregate CPU steal ticks and percentage since boot.",
	"get_hugepages":            "Huge page pool counts and memory in KiB.",
	"get_balloon_memory":       "Balloon page event counters since boot.",
	"get_numa_balance":         "NUMA allocation hits, misses and locality by node.",
	"get_disk_queue":           "Current in-flight requests per block device.",
	"get_raid_rebuild":         "Live Linux MD synchronization progress.",
	"get_inode_exhaustion":     "Inode utilization and configured warning thresholds.",
	"get_bonding_status":       "Bond mode, active slave and member states.",
	"get_bridge_status":        "Bridge STP state and member ports.",
	"get_tcp_retransmissions":  "TCP retransmission deltas over the last sampling interval.",
	"get_network_saturation":   "Per-direction traffic relative to reported link rate.",
	"get_socket_pressure":      "TCP socket memory relative to kernel page thresholds.",
	"get_multipath_status":     "SCSI path states for device-mapper multipath maps. Excludes WWIDs.",
	"get_btrfs_status":         "Btrfs allocation and device errors, without filesystem UUIDs.",
	"get_lvm_status":           "Read-only LVM inventory of physical volumes, groups and logical volumes.",
	"get_zfs_health":           "ZFS pool and device health and read, write and checksum error counters.",
	"get_container_health":     "Observed restart rates, possible restart loops, OOM deltas and explicit unlimited cgroup settings.",
	"get_container_processes":  "Map visible PIDs to Docker and Podman IDs. Optional exact pid filter.",
	"get_kernel_taint":         "Linux kernel taint bit mask.",
	"get_entropy":              "Available kernel entropy in bits.",
	"get_time_drift":           "Local chrony tracking offset and frequency estimates.",

	"get_agent_status":        "Daemon version, memory, uptime, isolation and snapshot freshness.",
	"list_failed_services":    "Failed systemd services in the last snapshot.",
	"get_service_status":      "Service state and available resource counters, optionally filtered by exact unit name.",
	"get_service_resources":   "Systemd unit memory, tasks and cumulative CPU time where accounting is enabled.",
	"get_service_restarts":    "Systemd services reporting restarts.",
	"list_containers":         "Cached Docker state, restart counts, OOM and health from local metadata.",
	"get_container_resources": "Live Docker cgroup v2 resource counters and limits.",
	"get_gpu_amd":             "AMD GPU load, temperature and VRAM use.",
	"get_gpu_nvidia":          "NVIDIA GPU load, memory, temperature and power.",
	"get_zfs_pools":           "ZFS pool space and online state.",
	"get_dmi_memory":          "Installed memory module capacities.",
	"get_pci_inventory":       "Numeric PCI class, vendor and device IDs.",
	"get_clock_sync":          "Chrony offset, clock frequency and dispersion.",
	"get_network_drivers":     "NIC error and packet counters by interface index.",
	"get_md_details":          "MD member count by array index.",
	"get_ipmi_sensors":        "Local IPMI sensor readings without labels.",
	"get_cpu_power":           "CPU package power, temperature and busy frequency.",

	"discover_metrics":    "List currently available diagnostic names for get_metrics or Code Mode.",
	"get_metrics":         "Read a single available metric by name with optional arguments.",
	"diagnose_host":       "Run a fixed read-only diagnostic scenario. Returns findings, evidence and missing checks.",
	"get_health_summary":  "Check memory, storage, PSI, RAID, temperatures and service health. Unknown indicates missing evidence.",
	"get_metrics_history": "Recent in-memory load, CPU, memory, swap and network counters. CPU -1 means no previous sample.",
	"get_pressure":        "Linux PSI averages and cumulative stall time.",
	"get_socket_summary":  "Aggregate protocol socket usage without endpoints.",
	"get_tcp_stats":       "TCP retransmissions, connection and error counters.",
	"get_swap_stats":      "Paging, swap, page faults and OOM counters.",
	"get_file_limits":     "Kernel file handle allocation and limit.",
	"get_raid_status":     "Linux MD array state and member availability.",
	"get_cpu_frequency":   "Current CPU clock policies and frequency limits.",
	"get_interrupts":      "Interrupt counts by CPU and IRQ.",
	"get_softirqs":        "Software interrupt counts by CPU and category.",
	"get_disk_inodes":     "Total and free inode counts for supported local mounts.",

	"get_disk_io":          "One-second disk throughput, latency, queue depth and utilization sample. Check age_seconds.",
	"get_cpu_usage":        "One-second utilization and I/O wait sample per logical CPU. Check age_seconds.",
	"get_vm_activity":      "One-second sample of swap activity, runnable and blocked tasks, interrupts and context switches. Check age_seconds.",
	"get_numa_stats":       "Cached per-node NUMA allocation counters since boot.",
	"get_cpu_topology":     "Cached mapping of logical CPUs to cores, sockets and NUMA nodes.",
	"get_disk_geometry":    "Cached sector sizes, I/O alignment and discard limits in bytes.",
	"list_tools":           "List available diagnostic tools.",
	"list_processes":       "Show process resource usage without command lines.",
	"get_sysctl":           "Read selected kernel tuning metrics.",
	"get_memory":           "Summarize memory and swap usage.",
	"get_load":             "Show load averages and CPU count.",
	"get_capabilities":     "Kernel, init, cgroup, process confinement and available metrics.",
	"get_uptime":           "Show uptime and boot time.",
	"list_disks":           "List block devices and I/O counters.",
	"get_disk_smart":       "Read the latest SMART snapshot. Check stale and health before using it. No device I/O.",
	"get_hardware_sensors": "Read cached lm-sensors temperatures, voltages and fan speeds, with sample age.",
	"get_disk_usage":       "Show capacity of supported local mounts.",
	"get_temperatures":     "Read thermal and hwmon temperatures from sysfs.",
	"get_interfaces":       "List network interfaces and traffic counters.",
	"get_network_summary":  "Aggregate network traffic counters.",
	"get_system_info":      "Show kernel, OS and hardware model.",
	"get_cpu_info":         "Summarize CPU models, vendors and flags.",
	"list_filesystems":     "List mount points and supported filesystem types.",
	"code_mode":            "Run bounded JSON steps over diagnostic results.",
}

func toolHandler(maxBytes int64, fn func(context.Context, map[string]any) (any, error)) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args map[string]any
		if len(req.Params.Arguments) > 0 {
			if err := limitjson.Validate(req.Params.Arguments, 30, 200000); err != nil {
				return errorResult("invalid arguments JSON"), nil
			}
			if err := json.Unmarshal(req.Params.Arguments, &args); err != nil || args == nil {
				return errorResult("arguments must be a JSON object"), nil
			}
		}
		out, err := fn(ctx, args)
		if err != nil {
			// Do not return paths, parser diagnostics or caller-supplied values.
			switch {
			case errors.Is(err, context.Canceled):
				return errorResult("request canceled"), nil
			case errors.Is(err, context.DeadlineExceeded):
				return errorResult("request timed out"), nil
			case errors.Is(err, fs.ErrNotExist), errors.Is(err, fs.ErrPermission), errors.Is(err, diag.ErrPathNotAllowed):
				return errorResult("diagnostic source unavailable"), nil
			default:
				return errorResult("diagnostic failed or arguments invalid"), nil
			}
		}
		b, err := json.Marshal(out)
		if err != nil {
			return errorResult("failed to encode result"), nil
		}
		if maxBytes > 0 && int64(len(b)) > maxBytes {
			return errorResult("result exceeds output limit"), nil
		}
		return &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: string(b)}},
			StructuredContent: out,
		}, nil
	}
}

func errorResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: msg}},
		IsError: true,
	}
}
