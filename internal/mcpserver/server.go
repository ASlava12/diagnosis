// Package mcpserver wires diagnostic services into an MCP server.
package mcpserver

import (
	"context"
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ASlava12/diagnosis/internal/codemode"
	"github.com/ASlava12/diagnosis/internal/diag"
	"github.com/ASlava12/diagnosis/internal/limitjson"
)

// Options configures the MCP server.
type Options struct {
	Name           string
	Version        string
	Diag           *diag.Service
	CodeModeLimits codemode.Limits
}

// NewServer creates an MCP server with read-only diagnostic tools.
func NewServer(opts Options) *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{Name: opts.Name, Version: opts.Version}, nil)
	limits := opts.CodeModeLimits
	opts.Diag.ConfigureCodeModeLimits(limits)
	if limits.MaxSteps <= 0 {
		limits.MaxSteps = 50
	}
	if limits.MaxIterations <= 0 {
		limits.MaxIterations = 2000
	}
	if limits.MaxResultItems <= 0 {
		limits.MaxResultItems = 1000
	}
	if limits.MaxDepth <= 0 {
		limits.MaxDepth = 30
	}

	addGenericTool(srv, opts.Diag)
	addSimpleTool(srv, "list_processes", "List Linux processes from /proc with read-only filters and sorting.", listProcessesSchema(), func(ctx context.Context, args map[string]any) (any, error) {
		return opts.Diag.ListProcesses(ctx, args)
	})
	addSimpleTool(srv, "get_sysctl", "Read sysctl-like values from /proc/sys as flat and nested maps.", sysctlSchema(), func(ctx context.Context, args map[string]any) (any, error) {
		return opts.Diag.Sysctl(ctx, args)
	})
	addSimpleTool(srv, "read_proc", "Read one file under /proc. Path is resolved and restricted to /proc.", pathSchema("Relative or absolute /proc path to read."), func(ctx context.Context, args map[string]any) (any, error) {
		return opts.Diag.ReadFileArg(ctx, opts.Diag.BaseProc, args)
	})
	addSimpleTool(srv, "list_proc", "List one directory under /proc. Path is resolved and restricted to /proc.", pathSchema("Relative or absolute /proc directory to list."), func(ctx context.Context, args map[string]any) (any, error) {
		return opts.Diag.ListDirArg(ctx, opts.Diag.BaseProc, args)
	})
	addSimpleTool(srv, "read_sys", "Read one file under /sys. Path is resolved and restricted to /sys.", pathSchema("Relative or absolute /sys path to read."), func(ctx context.Context, args map[string]any) (any, error) {
		return opts.Diag.ReadFileArg(ctx, opts.Diag.BaseSys, args)
	})
	addSimpleTool(srv, "list_sys", "List one directory under /sys. Path is resolved and restricted to /sys.", pathSchema("Relative or absolute /sys directory to list."), func(ctx context.Context, args map[string]any) (any, error) {
		return opts.Diag.ListDirArg(ctx, opts.Diag.BaseSys, args)
	})
	addNoArgTool(srv, "get_memory", "Read /proc/meminfo and calculate memory usage.", func(ctx context.Context) (any, error) {
		return opts.Diag.Memory(ctx)
	})
	addNoArgTool(srv, "get_load", "Read /proc/loadavg and CPU count.", func(ctx context.Context) (any, error) {
		return opts.Diag.Load(ctx)
	})
	addNoArgTool(srv, "get_uptime", "Read /proc/uptime and boot time.", func(ctx context.Context) (any, error) {
		return opts.Diag.Uptime(ctx)
	})
	addNoArgTool(srv, "list_disks", "Enumerate block devices from /proc/partitions, /sys/block and diskstats.", func(ctx context.Context) (any, error) {
		return opts.Diag.ListDisks(ctx)
	})
	addSimpleTool(srv, "get_disk_usage", "Run read-only df for a mount path or all mounts.", diskUsageSchema(), func(ctx context.Context, args map[string]any) (any, error) {
		return opts.Diag.DiskUsage(ctx, args)
	})
	addSimpleTool(srv, "get_disk_smart", "Collect SMART data from smartctl, nvme smart-log and hddtemp for one validated /dev device.", deviceSchema(), func(ctx context.Context, args map[string]any) (any, error) {
		return opts.Diag.DiskSmart(ctx, args)
	})
	addNoArgTool(srv, "get_temperatures", "Collect temperatures from /sys/class/thermal, /sys/class/hwmon and sensors CLI when available.", func(ctx context.Context) (any, error) {
		return opts.Diag.Temperatures(ctx)
	})
	addNoArgTool(srv, "get_interfaces", "Read network interfaces from /sys/class/net.", func(ctx context.Context) (any, error) {
		return opts.Diag.Interfaces(ctx)
	})
	addNoArgTool(srv, "get_network_summary", "Aggregate network interface byte counters.", func(ctx context.Context) (any, error) {
		return opts.Diag.NetworkSummary(ctx)
	})
	addNoArgTool(srv, "get_system_info", "Read kernel, OS release, hostname and DMI identity facts.", func(ctx context.Context) (any, error) {
		return opts.Diag.SystemInfo(ctx)
	})
	addNoArgTool(srv, "get_cpu_info", "Summarize /proc/cpuinfo: CPU count, models, vendors and flags.", func(ctx context.Context) (any, error) {
		return opts.Diag.CPUInfo(ctx)
	})
	addNoArgTool(srv, "list_filesystems", "Read /proc/mounts and /proc/filesystems.", func(ctx context.Context) (any, error) {
		return opts.Diag.Filesystems(ctx)
	})
	addNoArgTool(srv, "get_dns", "Read /etc/resolv.conf and hostname configuration.", func(ctx context.Context) (any, error) {
		return opts.Diag.DNS(ctx)
	})
	addSimpleTool(srv, "code_mode", "Run a minimal safe diagnostic Code Mode DSL: JSON steps that call only read-only diagnostic tools.", codeModeSchema(), func(ctx context.Context, args map[string]any) (any, error) {
		return opts.Diag.CodeMode(ctx, args)
	})

	return srv
}

func addGenericTool(srv *mcp.Server, svc *diag.Service) {
	srv.AddTool(&mcp.Tool{
		Name:        "list_tools",
		Description: "List available read-only diagnostic tools and security limits.",
		InputSchema: emptyObject(),
	}, toolHandler(func(ctx context.Context, args map[string]any) (any, error) {
		return svc.ListTools(ctx, args)
	}))
}

func addSimpleTool(srv *mcp.Server, name, description string, schema any, fn func(context.Context, map[string]any) (any, error)) {
	srv.AddTool(&mcp.Tool{Name: name, Description: description, InputSchema: schema}, toolHandler(fn))
}

func addNoArgTool(srv *mcp.Server, name, description string, fn func(context.Context) (any, error)) {
	srv.AddTool(&mcp.Tool{Name: name, Description: description, InputSchema: emptyObject()}, toolHandler(func(ctx context.Context, _ map[string]any) (any, error) {
		return fn(ctx)
	}))
}

func toolHandler(fn func(context.Context, map[string]any) (any, error)) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args map[string]any
		if len(req.Params.Arguments) > 0 {
			if err := limitjson.Validate(req.Params.Arguments, 30, 200000); err != nil {
				return errorResult("invalid arguments json: " + err.Error()), nil
			}
			if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
				return errorResult("invalid arguments: " + err.Error()), nil
			}
		}
		out, err := fn(ctx, args)
		if err != nil {
			return errorResult(err.Error()), nil
		}
		b, err := json.MarshalIndent(out, "", "  ")
		if err != nil {
			return errorResult("failed to encode result: " + err.Error()), nil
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

func emptyObject() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false}
}

func objectSchema(properties map[string]any, required ...string) map[string]any {
	if required == nil {
		required = []string{}
	}
	return map[string]any{
		"type":                 "object",
		"properties":           properties,
		"required":             required,
		"additionalProperties": false,
	}
}

func listProcessesSchema() map[string]any {
	return objectSchema(map[string]any{
		"limit":     intProp("Maximum number of processes to return. Default 100."),
		"sort_by":   stringProp("Sort by pid, name, comm, state, user, mem, rss_kb, cpu_percent, time/cpu/utime/stime, threads, etime/age/start."),
		"order":     stringProp("asc or desc. Default asc."),
		"sample_ms": intProp("CPU sampling window in milliseconds. Default 250."),
		"where":     map[string]any{"type": "object", "description": "Filter map. Values may be exact, or a condition string like \">=5\", \"<10\", \"contains:nginx\", \"matches:^sshd$\", \"not:0\", or an object like {\"op\":\"contains\",\"value\":\"nginx\"}.", "additionalProperties": true},
	})
}

func sysctlSchema() map[string]any {
	return objectSchema(map[string]any{
		"name":    stringProp("Dotted sysctl name, e.g. vm.swappiness."),
		"filter":  stringProp("Regex filter for sysctl names."),
		"pattern": stringProp("Alias for filter."),
		"limit":   intProp("Maximum sysctl entries to return. Default 500."),
	})
}

func pathSchema(desc string) map[string]any {
	return objectSchema(map[string]any{"path": stringProp(desc)}, "path")
}

func deviceSchema() map[string]any {
	return objectSchema(map[string]any{"device": stringProp("Block device path, e.g. /dev/sda or /dev/nvme0n1.")}, "device")
}

func diskUsageSchema() map[string]any {
	return objectSchema(map[string]any{"mount": stringProp("Absolute mount path. Omit for df -P for all filesystems.")})
}

func codeModeSchema() map[string]any {
	return objectSchema(map[string]any{
		"version": map[string]any{"type": "integer", "description": "Program format version. Omit or use 1."},
		"limits":  codeModeLimitsSchema(),
		"steps":   map[string]any{"type": "array", "description": "Ordered safe diagnostic steps.", "items": map[string]any{"type": "object", "additionalProperties": true}},
		"output":  stringProp("Optional expression selecting final output, e.g. #summary."),
		"program": map[string]any{"description": "Full program object; if present, other fields may be omitted."},
	})
}

func codeModeLimitsSchema() map[string]any {
	return objectSchema(map[string]any{
		"max_steps":        intProp("Maximum number of steps."),
		"max_iterations":   intProp("Maximum loop/map iterations."),
		"max_result_items": intProp("Maximum items in returned arrays/maps."),
		"max_depth":        intProp("Maximum result nesting depth."),
	})
}

func stepSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"id":     stringProp("Step id. Other steps reference output as #id."),
			"call":   stringProp("Diagnostic tool name to call."),
			"args":   map[string]any{"type": "object", "description": "Tool arguments. Values may be literal or expressions.", "additionalProperties": true},
			"op":     map[string]any{"type": "string", "description": "Safe operation: filter, map, foreach, object, take, drop, sort, unique, reduce, merge, keys, values, count, first, last, sum, min, max.", "enum": []any{"filter", "map", "foreach", "object", "take", "drop", "sort", "unique", "reduce", "merge", "keys", "values", "count", "first", "last", "sum", "min", "max"}},
			"source": map[string]any{"description": "Input value or expression for operations."},
			"where":  map[string]any{"type": "object", "description": "Filter conditions. Values may be exact or conditions like \">=5\", \"contains:nginx\".", "additionalProperties": true},
			"fields": map[string]any{"type": "object", "description": "Object/map fields; values are expressions. Inside map/foreach item is accessible as item or #item.", "additionalProperties": true},
			"alias":  stringProp("Variable name for each foreach item. Default item."),
			"max":    intProp("Maximum foreach iterations for this step."),
			"steps":  map[string]any{"type": "array", "description": "Inner steps for foreach.", "items": map[string]any{"type": "object", "additionalProperties": true}},
			"output": stringProp("Expression selecting output from foreach inner steps."),
			"count":  intProp("take count."),
			"drop":   intProp("drop count."),
			"by":     stringProp("Field path for sort, unique, reduce."),
			"order":  map[string]any{"type": "string", "enum": []any{"asc", "desc"}, "description": "Sort order."},
			"expr":   stringProp("Expression for reduce or map value."),
			"reduce": map[string]any{"type": "string", "enum": []any{"sum", "min", "max"}, "description": "Reduce kind when op is reduce."},
		},
		"additionalProperties": false,
	}
}

func stringProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func intProp(desc string) map[string]any {
	return map[string]any{"type": "integer", "minimum": 0, "description": desc}
}

func programBytes(args map[string]any) ([]byte, error) {
	if v, ok := args["program"]; ok {
		switch x := v.(type) {
		case string:
			return []byte(x), nil
		case json.RawMessage:
			return x, nil
		case []byte:
			return x, nil
		default:
			return json.Marshal(x)
		}
	}
	return json.Marshal(args)
}
