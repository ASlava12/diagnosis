package diag

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ASlava12/diagnosis/internal/codemode"
)

// Service wires together the safe filesystem and the command runner.
type Service struct {
	FS       *SafeFS
	Runner   *Runner
	BaseProc string
	BaseSys  string
	BaseEtc  string
	Limits   Limits
}

// Limits bounds the size and complexity of tool responses.
type Limits struct {
	MaxResultItems int
	MaxOutputBytes int64
	MaxSteps       int
	MaxIterations  int
	MaxProcessScan int
	MaxCPUSample   int
	MaxDepth       int
}

// DefaultService returns a service bound to local Linux pseudo-filesystems.
func DefaultService(timeout time.Duration, maxOutput int64) *Service {
	if maxOutput <= 0 {
		maxOutput = 2 << 20
	}
	roots := []string{"/proc", "/sys", "/etc"}
	return &Service{
		FS:       NewSafeFS(roots...),
		Runner:   NewDefaultRunner(timeout, maxOutput),
		BaseProc: "/proc",
		BaseSys:  "/sys",
		BaseEtc:  "/etc",
		Limits: Limits{
			MaxResultItems: 1000,
			MaxOutputBytes: maxOutput,
			MaxSteps:       50,
			MaxIterations:  2000,
			MaxProcessScan: 5000,
			MaxCPUSample:   200,
			MaxDepth:       30,
		},
	}
}

// Tools is the list of low-level diagnostic tools exposed through MCP.
var Tools = []string{
	"list_processes",
	"get_sysctl",
	"read_proc",
	"list_proc",
	"read_sys",
	"list_sys",
	"get_memory",
	"get_load",
	"get_uptime",
	"list_disks",
	"get_disk_usage",
	"get_disk_smart",
	"get_temperatures",
	"get_interfaces",
	"get_network_summary",
	"get_system_info",
	"get_cpu_info",
	"list_filesystems",
	"get_dns",
	"code_mode",
}

// Call dispatches a single low-level diagnostic tool call.
func (s *Service) Call(ctx context.Context, name string, args map[string]any) (any, error) {
	switch name {
	case "list_processes":
		return s.ListProcesses(ctx, args)
	case "get_sysctl":
		return s.Sysctl(ctx, args)
	case "read_proc":
		return s.ReadFileArg(ctx, s.BaseProc, args)
	case "list_proc":
		return s.ListDirArg(ctx, s.BaseProc, args)
	case "read_sys":
		return s.ReadFileArg(ctx, s.BaseSys, args)
	case "list_sys":
		return s.ListDirArg(ctx, s.BaseSys, args)
	case "get_memory":
		return s.Memory(ctx)
	case "get_load":
		return s.Load(ctx)
	case "get_uptime":
		return s.Uptime(ctx)
	case "list_disks":
		return s.ListDisks(ctx)
	case "get_disk_usage":
		return s.DiskUsage(ctx, args)
	case "get_disk_smart":
		return s.DiskSmart(ctx, args)
	case "get_temperatures":
		return s.Temperatures(ctx)
	case "get_interfaces":
		return s.Interfaces(ctx)
	case "get_network_summary":
		return s.NetworkSummary(ctx)
	case "get_system_info":
		return s.SystemInfo(ctx)
	case "get_cpu_info":
		return s.CPUInfo(ctx)
	case "list_filesystems":
		return s.Filesystems(ctx)
	case "get_dns":
		return s.DNS(ctx)
	case "code_mode":
		return s.CodeMode(ctx, args)
	default:
		return nil, fmt.Errorf("unknown tool %q", name)
	}
}

// ListTools returns available tools and descriptions.
func (s *Service) ListTools(ctx context.Context, args map[string]any) (any, error) {
	return map[string]any{
		"tools":            Tools,
		"allowed_commands": []string{"smartctl", "nvme", "hddtemp", "sensors", "df"},
		"read_only":        true,
	}, nil
}

func (s *Service) ReadFileArg(ctx context.Context, base string, args map[string]any) (any, error) {
	p := getString(args, "path")
	if p == "" {
		return nil, errors.New("path is required")
	}
	path, err := safeJoin(base, p)
	if err != nil {
		return nil, err
	}
	data, truncated, err := s.FS.ReadFileUnderCapped(base, path, s.Limits.MaxOutputBytes)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"path":      filepath.Clean(p),
		"bytes":     len(data),
		"truncated": truncated,
		"text":      strings.ToValidUTF8(string(data), "\ufffd"),
	}, nil
}

func (s *Service) ListDirArg(ctx context.Context, base string, args map[string]any) (any, error) {
	p := getString(args, "path")
	if p == "" {
		p = "/"
	}
	path, err := safeJoin(base, p)
	if err != nil {
		return nil, err
	}
	names, err := s.FS.ReadDirUnder(base, path)
	if err != nil {
		return nil, err
	}
	if len(names) > s.Limits.MaxResultItems {
		names = names[:s.Limits.MaxResultItems]
	}
	return map[string]any{"path": filepath.Clean(p), "entries": names}, nil
}

func safeJoin(base, rel string) (string, error) {
	base = filepath.Clean(base)
	rel = filepath.Clean(strings.TrimSpace(rel))
	if rel == "." {
		rel = "/"
	}
	if filepath.IsAbs(rel) {
		rel = rel[len(filepath.VolumeName(rel)):]
		if base == "/" {
			return filepath.Clean(rel), nil
		}
		if !strings.HasPrefix(rel, base) {
			rel = filepath.Join(base, rel)
		}
		return filepath.Clean(rel), nil
	}
	if strings.HasPrefix(rel, "..") {
		return "", fmt.Errorf("path %q escapes the diagnostic root", rel)
	}
	return filepath.Join(base, rel), nil
}

func getString(m map[string]any, k string) string {
	if v, ok := m[k]; ok {
		switch s := v.(type) {
		case string:
			return strings.TrimSpace(s)
		default:
			return strings.TrimSpace(fmt.Sprint(s))
		}
	}
	return ""
}

func getInt(m map[string]any, k string, def int) int {
	if v, ok := m[k]; ok {
		switch n := v.(type) {
		case int:
			return n
		case int64:
			return int(n)
		case float64:
			return int(n)
		case string:
			if p, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
				return p
			}
		}
	}
	return def
}

func getBool(m map[string]any, k string) bool {
	if v, ok := m[k]; ok {
		switch b := v.(type) {
		case bool:
			return b
		case string:
			return strings.EqualFold(strings.TrimSpace(b), "true")
		}
	}
	return false
}

// ConfigureCodeModeLimits updates the service's Code Mode execution limits.
func (s *Service) ConfigureCodeModeLimits(l codemode.Limits) {
	if l.MaxSteps > 0 {
		s.Limits.MaxSteps = l.MaxSteps
	}
	if l.MaxIterations > 0 {
		s.Limits.MaxIterations = l.MaxIterations
	}
	if l.MaxResultItems > 0 {
		s.Limits.MaxResultItems = l.MaxResultItems
	}
	if l.MaxDepth > 0 {
		s.Limits.MaxDepth = l.MaxDepth
	}
}

func jsonCompact(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
