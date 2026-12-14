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

// Keep method expressions, not bound methods. Full and Linux-only servers
// share the table but must always dispatch on their own service.
type coreHandler func(*Service, context.Context, result) (any, error)

func noArgs(f func(*Service, context.Context) (any, error)) coreHandler {
	return func(s *Service, ctx context.Context, _ result) (any, error) { return f(s, ctx) }
}

var coreTools map[string]coreHandler

func init() {
	coreTools = map[string]coreHandler{
		"get_agent_status":    noArgs((*Service).agentStatus),
		"get_health_summary":  (*Service).healthSummary,
		"diagnose_host":       (*Service).diagnose,
		"get_disk_inodes":     (*Service).inodes,
		"list_processes":      (*Service).ListProcesses,
		"get_sysctl":          (*Service).Sysctl,
		"get_memory":          noArgs((*Service).Memory),
		"get_load":            noArgs((*Service).Load),
		"get_capabilities":    noArgs((*Service).capabilities),
		"get_uptime":          noArgs((*Service).Uptime),
		"list_disks":          noArgs((*Service).ListDisks),
		"get_disk_usage":      (*Service).DiskUsage,
		"get_temperatures":    noArgs((*Service).Temperatures),
		"get_interfaces":      noArgs((*Service).Interfaces),
		"get_network_summary": noArgs((*Service).NetworkSummary),
		"get_system_info":     noArgs((*Service).SystemInfo),
		"get_cpu_info":        noArgs((*Service).CPUInfo),
		"list_filesystems":    noArgs((*Service).Filesystems),
		"code_mode":           (*Service).CodeMode,
		"list_tools":          (*Service).ListTools,
	}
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
