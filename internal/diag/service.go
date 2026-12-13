package diag

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/ASlava12/diagnosis/internal/codemode"
	"github.com/ASlava12/diagnosis/internal/snapshot"
)

// Service wires together fixed diagnostic sources.
type Service struct {
	Landlock                           bool
	LinuxOnly                          bool
	Version                            string
	runtimeState                       *runtimeState
	Sandbox                            string
	Compact                            bool
	Warning, Critical, PressureWarning float64
	history                            *ring
	FS                                 *SafeFS
	SnapshotFile                       string
	UtilityRoot                        string
	BaseProc                           string
	BaseSys                            string
	BaseEtc                            string
	Limits                             Limits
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
func DefaultService(maxOutput int64) *Service {
	if maxOutput <= 0 {
		maxOutput = 2 << 20
	}
	defaults := codemode.DefaultLimits()
	roots := []string{"/proc", "/sys", "/etc", "/usr/lib", snapshot.Directory, snapshot.StatusDir, snapshot.DockerDir}
	return &Service{runtimeState: newRuntimeState(),
		FS:           NewSafeFS(roots...),
		SnapshotFile: snapshot.File,
		UtilityRoot:  "/",
		BaseProc:     "/proc",
		BaseSys:      "/sys",
		BaseEtc:      "/etc",
		Limits: Limits{
			MaxResultItems: defaults.MaxResultItems,
			MaxOutputBytes: maxOutput,
			MaxSteps:       defaults.MaxSteps,
			MaxIterations:  defaults.MaxIterations,
			MaxProcessScan: 5000,
			MaxCPUSample:   200,
			MaxDepth:       defaults.MaxDepth,
		},
	}
}

type handler func(context.Context, map[string]any) (any, error)

func simple(fn func(context.Context) (any, error)) handler {
	return func(ctx context.Context, _ map[string]any) (any, error) { return fn(ctx) }
}

// Both MCP and Code Mode dispatch exclusively through this registry.
func (s *Service) registry() map[string]handler {
	tools := map[string]handler{
		"get_agent_status":    simple(s.agentStatus),
		"get_health_summary":  s.healthSummary,
		"diagnose_host":       s.diagnose,
		"get_disk_inodes":     s.inodes,
		"list_processes":      s.ListProcesses,
		"get_sysctl":          s.Sysctl,
		"get_memory":          simple(s.Memory),
		"get_load":            simple(s.Load),
		"get_capabilities":    simple(s.capabilities),
		"get_uptime":          simple(s.Uptime),
		"list_disks":          simple(s.ListDisks),
		"get_disk_usage":      s.DiskUsage,
		"get_temperatures":    simple(s.Temperatures),
		"get_interfaces":      simple(s.Interfaces),
		"get_network_summary": simple(s.NetworkSummary),
		"get_system_info":     simple(s.SystemInfo),
		"get_cpu_info":        simple(s.CPUInfo),
		"list_filesystems":    simple(s.Filesystems),
		"code_mode":           s.CodeMode,
		"list_tools":          s.ListTools,
	}
	if s.history != nil {
		tools["get_metrics_history"] = s.recent
	}
	return tools
}

func (s *Service) ListTools(ctx context.Context, args map[string]any) (any, error) {
	return map[string]any{"tools": s.Tools(), "allowed_commands": []string{}, "read_only": true}, nil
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
