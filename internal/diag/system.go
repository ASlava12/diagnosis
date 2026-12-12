package diag

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ASlava12/diagnosis/internal/saferegex"
)

// Sysctl reads /proc/sys values as both nested and flat maps.
func (s *Service) Sysctl(ctx context.Context, rawArgs map[string]any) (any, error) {
	args := normalizeArgs(rawArgs)
	if name := getString(args, "name"); name != "" {
		v, err := s.sysValue(strings.ReplaceAll(name, ".", "/"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"name": name, "value": v, "path": filepath.Join(s.BaseProc, "sys", strings.ReplaceAll(name, ".", "/"))}, nil
	}

	matchFilter, err := compileFilter(getString(args, "filter"), getString(args, "pattern"))
	if err != nil {
		return nil, err
	}
	limit := getInt(args, "limit", 500)
	root := filepath.Join(s.BaseProc, "sys")
	flat := map[string]any{}
	nested := map[string]any{}
	err = s.walkFiles(ctx, root, limit, func(path string, data []byte) error {
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return nil
		}
		name := strings.ReplaceAll(rel, string(filepath.Separator), ".")
		if matchFilter != nil && !matchFilter(name) {
			return nil
		}
		v := parseSysValue(data)
		flat[name] = v
		setNested(nested, strings.Split(name, "."), v)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"count": len(flat), "flat": flat, "nested": nested}, nil
}

// Memory reads /proc/meminfo.
func (s *Service) Memory(ctx context.Context) (any, error) {
	kv := s.kvFile(filepath.Join(s.BaseProc, "meminfo"))
	total := parseFirstUint(kv["MemTotal"]) * 1024
	free := parseFirstUint(kv["MemFree"]) * 1024
	available := parseFirstUint(kv["MemAvailable"]) * 1024
	buffers := parseFirstUint(kv["Buffers"]) * 1024
	cached := parseFirstUint(kv["Cached"]) * 1024
	swapTotal := parseFirstUint(kv["SwapTotal"]) * 1024
	swapFree := parseFirstUint(kv["SwapFree"]) * 1024
	used := uint64(0)
	if total > available {
		used = total - available
	}
	usedPercent := 0.0
	if total > 0 {
		usedPercent = float64(used) / float64(total) * 100
	}
	swapUsed := uint64(0)
	if swapTotal > swapFree {
		swapUsed = swapTotal - swapFree
	}
	out := map[string]any{
		"total_bytes":      total,
		"free_bytes":       free,
		"available_bytes":  available,
		"used_bytes":       used,
		"used_percent":     usedPercent,
		"buffers_bytes":    buffers,
		"cached_bytes":     cached,
		"swap_total_bytes": swapTotal,
		"swap_free_bytes":  swapFree,
		"swap_used_bytes":  swapUsed,
		"raw":              kv,
	}
	return out, nil
}

// Load reads /proc/loadavg.
func (s *Service) Load(ctx context.Context) (any, error) {
	line := s.readTrim(filepath.Join(s.BaseProc, "loadavg"))
	fields := strings.Fields(line)
	out := map[string]any{}
	if len(fields) > 2 {
		out["load1"] = parseFloat(fields[0])
		out["load5"] = parseFloat(fields[1])
		out["load15"] = parseFloat(fields[2])
	}
	if len(fields) > 3 {
		procPart := strings.SplitN(fields[3], "/", 2)
		if len(procPart) > 0 {
			out["running_processes"] = parseUint(procPart[0])
		}
		if len(procPart) > 1 {
			out["total_processes"] = parseUint(procPart[1])
		}
	}
	if len(fields) > 4 {
		out["last_pid"] = parseInt(fields[4])
	}
	out["raw"] = line
	out["cpu_count"] = s.cpuCount(ctx)
	return out, nil
}

// Uptime reads /proc/uptime and /proc/stat btime when present.
func (s *Service) Uptime(ctx context.Context) (any, error) {
	line := s.readTrim(filepath.Join(s.BaseProc, "uptime"))
	fields := strings.Fields(line)
	seconds := 0.0
	if len(fields) > 0 {
		seconds = parseFloat(fields[0])
	}
	out := map[string]any{
		"uptime_seconds": seconds,
		"boot_time_unix": s.bootTimeSeconds(),
		"now_unix":       time.Now().Unix(),
	}
	if seconds > 0 {
		d := time.Duration(seconds * float64(time.Second))
		out["uptime"] = fmt.Sprintf("%dd %dh %dm", int(d.Hours())/24, int(d.Hours())%24, int(d.Minutes())%60)
	}
	return out, nil
}

func (s *Service) cpuCount(ctx context.Context) int {
	cpu := filepath.Join(s.BaseProc, "cpu")
	entries, err := s.FS.ReadDir(cpu)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if strings.HasPrefix(e, "cpu") && len(e) > 3 {
			if _, err := strconv.Atoi(e[3:]); err == nil {
				n++
			}
		}
	}
	return n
}

func (s *Service) clockTicksPerSec() int64 {
	// USER_HZ is fixed at 100 on Linux; keep an explicit helper for tests.
	return 100
}

func (s *Service) bootTimeSeconds() int64 {
	for _, line := range strings.Split(s.readTrim(filepath.Join(s.BaseProc, "stat")), "\n") {
		if strings.HasPrefix(line, "btime ") {
			return parseInt(strings.TrimSpace(strings.TrimPrefix(line, "btime ")))
		}
	}
	return 0
}

func (s *Service) sysValue(rel string) (any, error) {
	rel = strings.TrimPrefix(rel, "/")
	path, err := safeJoin(filepath.Join(s.BaseProc, "sys"), rel)
	if err != nil {
		return nil, err
	}
	data, err := s.FS.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseSysValue(data), nil
}

func parseSysValue(b []byte) any {
	v := strings.TrimRight(strings.ToValidUTF8(string(b), "\ufffd"), "\n\x00 ")
	if v == "" {
		return ""
	}
	if v == "0" || v == "1" {
		return parseUint(v) == 1
	}
	if iv, err := strconv.ParseInt(v, 10, 64); err == nil {
		return iv
	}
	return v
}

func setNested(root map[string]any, parts []string, value any) {
	m := root
	for i, p := range parts {
		if i == len(parts)-1 {
			m[p] = value
			return
		}
		if next, ok := m[p].(map[string]any); ok {
			m = next
		} else {
			next := map[string]any{}
			m[p] = next
			m = next
		}
	}
}

func (s *Service) walkFiles(ctx context.Context, root string, max int, fn func(path string, data []byte) error) error {
	if max <= 0 {
		max = 1000
	}
	count := 0
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		if err != nil {
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() <= 0 || info.Size() > 4096 {
			return nil
		}
		if !s.FS.allowed(filepath.Clean(path)) {
			return nil
		}
		data, err := os.ReadFile(filepath.Clean(path))
		if err != nil {
			return nil
		}
		if err := fn(path, data); err != nil {
			return err
		}
		count++
		if count >= max {
			return filepath.SkipDir
		}
		return nil
	})
}

func (s *Service) kvFile(path string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(s.readTrim(path), "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		out[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	return out
}

func parseFirstUint(s string) uint64 {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return 0
	}
	return parseUint(fields[0])
}

func compileFilter(patterns ...string) (func(string) bool, error) {
	for _, p := range patterns {
		if p == "" {
			continue
		}
		// Validate the bounded pattern up front so a bad regex surfaces as an
		// error instead of silently filtering everything out.
		if _, err := saferegex.Match(p, ""); err != nil {
			return nil, err
		}
		pat := p
		return func(s string) bool {
			ok, err := saferegex.Match(pat, s)
			return err == nil && ok
		}, nil
	}
	return nil, nil
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
