package diag

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type result = map[string]any

func (s *Service) proc(name string) string { return s.readTrim(filepath.Join(s.BaseProc, name)) }
func (s *Service) sys(name string) string  { return s.readTrim(filepath.Join(s.BaseSys, name)) }

func (s *Service) linuxTools(requested string) map[string]handler {
	out := map[string]handler{}
	if s.FS == nil {
		return out
	}
	for name, fn := range map[string]func() result{
		"get_pressure":       s.pressure,
		"get_socket_summary": s.socketStats,
		"get_tcp_stats":      s.tcpStats,
		"get_swap_stats":     s.swapStats,
		"get_file_limits":    s.fileStats,
		"get_raid_status":    s.raid,
		"get_cpu_frequency":  s.frequencies,
		"get_interrupts":     func() result { return s.interrupts("interrupts") },
		"get_softirqs":       func() result { return s.interrupts("softirqs") },
	} {
		if requested != "" && name != requested {
			continue
		}
		if data := fn(); len(data) > 0 {
			out[name] = simple(func(context.Context) (any, error) { return data, nil })
		}
	}
	return out
}

func (s *Service) pressure() result { return s.pressureFor("") }
func (s *Service) pressureFor(only string) result {
	out := result{}
	for _, resource := range []string{"cpu", "io", "memory"} {
		if only != "" && only != resource {
			continue
		}
		levels := result{}
		for line := range strings.SplitSeq(s.proc("pressure/"+resource), "\n") {
			f := strings.Fields(line)
			if len(f) < 2 || f[0] != "some" && f[0] != "full" {
				continue
			}
			row := result{}
			for _, part := range f[1:] {
				k, v, _ := strings.Cut(part, "=")
				switch k {
				case "avg10", "avg60", "avg300":
					row[k] = parseFloat(v)
				case "total":
					row["total_us"] = parseUint(v)
				}
			}
			if len(row) > 0 {
				levels[f[0]] = row
			}
		}
		if len(levels) > 0 {
			out[resource] = levels
		}
	}
	return out
}

func (s *Service) socketStats() result {
	out := result{}
	for _, file := range []string{"net/sockstat", "net/sockstat6"} {
		for _, line := range strings.Split(s.proc(file), "\n") {
			f := strings.Fields(line)
			if len(f) < 3 {
				continue
			}
			row := result{}
			for i := 1; i+1 < len(f); i += 2 {
				row[f[i]] = parseUint(f[i+1])
			}
			out[strings.TrimSuffix(f[0], ":")] = row
		}
	}
	return out
}

func (s *Service) tcpStats() result {
	out := result{}
	for _, file := range []string{"net/snmp", "net/netstat"} {
		lines := strings.Split(s.proc(file), "\n")
		for i := 0; i+1 < len(lines); i += 2 {
			keys, vals := strings.Fields(lines[i]), strings.Fields(lines[i+1])
			if len(keys) != len(vals) || len(keys) < 2 || keys[0] != vals[0] || keys[0] != "Tcp:" && keys[0] != "TcpExt:" {
				continue
			}
			for j, k := range keys[1:] {
				switch k {
				case "ActiveOpens", "PassiveOpens", "AttemptFails", "EstabResets", "CurrEstab", "InSegs", "OutSegs", "RetransSegs", "InErrs", "OutRsts", "ListenOverflows", "ListenDrops", "TCPTimeouts", "TCPBacklogDrop":
					out[k] = parseUint(vals[j+1])
				}
			}
		}
	}
	return out
}

func (s *Service) swapStats() result {
	out := result{}
	for _, line := range strings.Split(s.proc("vmstat"), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		switch f[0] {
		case "pswpin", "pswpout", "pgfault", "pgmajfault", "oom_kill", "pgpgin", "pgpgout":
			out[f[0]] = parseUint(f[1])
		}
	}
	return out
}

func (s *Service) fileStats() result {
	f := strings.Fields(s.proc("sys/fs/file-nr"))
	if len(f) != 3 {
		return nil
	}
	return result{"allocated": parseUint(f[0]), "unused": parseUint(f[1]), "maximum": parseUint(f[2])}
}

var mdArray = regexp.MustCompile(`^(md[0-9]+)\s*:\s+(active|inactive)\s+(raid[0-9]+|linear|multipath)?`)
var mdMembers = regexp.MustCompile(`\[([U_]+)\]`)

func (s *Service) raid() result {
	var rows []result
	var row result
	for _, line := range strings.Split(s.proc("mdstat"), "\n") {
		if m := mdArray.FindStringSubmatch(line); m != nil {
			row = result{"name": m[1], "state": m[2], "level": m[3]}
			rows = append(rows, row)
		} else if row != nil {
			if m := mdMembers.FindStringSubmatch(line); m != nil {
				row["members"] = m[1]
				row["degraded"] = strings.Contains(m[1], "_")
			}
			for _, op := range []string{"recovery", "resync", "reshape", "check", "repair"} {
				if strings.Contains(line, op+" =") {
					row["operation"] = op
				}
			}
		}
	}
	if len(rows) == 0 {
		return nil
	}
	return result{"arrays": rows}
}

func (s *Service) frequencies() result {
	dirs, _ := s.FS.ReadDir(filepath.Join(s.BaseSys, "devices/system/cpu/cpufreq"))
	var items []result
	for _, dir := range dirs {
		id, err := strconv.Atoi(strings.TrimPrefix(dir, "policy"))
		if err != nil || !strings.HasPrefix(dir, "policy") {
			continue
		}
		base := "devices/system/cpu/cpufreq/" + dir + "/"
		value := parseUint(s.sys(base + "scaling_cur_freq"))
		if value == 0 {
			continue
		}
		items = append(items, result{"policy": id, "current_khz": value, "min_khz": parseUint(s.sys(base + "scaling_min_freq")), "max_khz": parseUint(s.sys(base + "scaling_max_freq")), "governor": s.sys(base + "scaling_governor")})
		if len(items) >= 128 {
			break
		}
	}
	if len(items) == 0 {
		return nil
	}
	return result{"policies": items}
}

func (s *Service) interrupts(file string) result {
	lines := strings.Split(s.proc(file), "\n")
	n := min(1024, len(strings.Fields(lines[0])))
	if n == 0 {
		return nil
	}
	totals := make([]uint64, n)
	classes := map[string]uint64{}
	for _, line := range lines[1:] {
		key, values, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		f := strings.Fields(values)
		if len(f) < n {
			continue
		}
		key = strings.TrimSpace(key)
		for i, v := range f[:n] {
			count, err := strconv.ParseUint(v, 10, 64)
			if err != nil {
				break
			}
			totals[i] += count
			if len(classes) < 256 {
				classes[key] += count
			}
		}
	}
	if len(classes) == 0 {
		return nil
	}
	return result{"per_cpu": totals, "by_irq": classes}
}

func (s *Service) inodes(ctx context.Context, args result) (any, error) {
	raw, err := s.DiskUsage(ctx, args)
	if err != nil {
		return nil, err
	}
	rows := raw.(result)["filesystems"].([]result)
	for _, r := range rows {
		delete(r, "total_bytes")
		delete(r, "available_bytes")
		delete(r, "used_bytes")
	}
	return result{"filesystems": rows}, nil
}

func pct(used, total uint64) float64 {
	if total == 0 {
		return 0
	}
	return float64(used) * 100 / float64(total)
}

func (s *Service) health(ctx context.Context) (any, error) {
	return s.healthFor(ctx, scenario{})
}

func (s *Service) healthFor(ctx context.Context, plan scenario) (any, error) {
	include := func(name string) bool {
		kind, _, _ := strings.Cut(name, " ")
		return plan.components == nil || slices.Contains(plan.components, kind)
	}
	checks := map[string]string{}
	issues := []result{}
	worst := 0
	record := func(name string, level int, detail string) {
		if !include(name) {
			return
		}
		if strings.HasPrefix(name, "smart ") {
			delete(checks, "smart")
		}
		checks[name] = []string{"unknown", "ok", "warning", "critical"}[level]
		worst = max(worst, level)
		if level >= 2 {
			issues = append(issues, result{"resource": name, "component": name, "reason": detail, "severity": checks[name], "detail": detail, "evidence": result{"observation": detail}, "recommendation": recommendation(name)})
		}
	}
	warn, crit, psi := s.Warning, s.Critical, s.PressureWarning
	if warn == 0 {
		warn = 90
	}
	if crit == 0 {
		crit = 97
	}
	if psi == 0 {
		psi = 20
	}
	usage := func(name string, v float64) {
		if !include(name) {
			return
		}
		level := 1
		if v >= warn {
			level = 2
		}
		if v >= crit {
			level = 3
		}
		record(name, level, fmt.Sprintf("%.1f%% used", v))
		if level >= 2 {
			issues[len(issues)-1]["evidence"] = result{"used_percent": v, "warning_percent": warn, "critical_percent": crit}
		}
	}
	for _, k := range []string{"memory", "filesystems", "smart", "raid", "pressure", "temperature", "systemd", "docker"} {
		if include(k) {
			checks[k] = "unknown"
		}
	}
	if s.LinuxOnly {
		delete(checks, "docker")
	}
	if slices.Contains(plan.components, "load") {
		checks["load"] = "unknown"
		raw, _ := s.Load(ctx)
		load := raw.(result)
		n := load["cpu_count"].(int)
		if avg, ok := load["load5"].(float64); ok && n > 0 {
			level := 1
			if avg > float64(n) {
				level = 2
			}
			record("load", level, "five-minute load exceeds online CPU count; includes I/O waits")
			if level == 2 {
				issues[len(issues)-1]["evidence"] = result{"load5": avg, "online_cpus": n}
			}
		}
	}
	if slices.Contains(plan.components, "conntrack") {
		checks["conntrack"] = "unknown"
	}
	if include("memory") {
		mem, _ := s.Memory(ctx)
		m := mem.(result)
		if m["total_bytes"].(uint64) > 0 && m["raw"].(map[string]string)["MemAvailable"] != "" {
			usage("memory", m["used_percent"].(float64))
		}
	}
	if include("filesystems") {
		if raw, err := s.DiskUsage(ctx, nil); err == nil {
			for _, r := range raw.(result)["filesystems"].([]result) {
				mount := r["mount"].(string)
				if total := r["total_bytes"].(uint64); total > 0 {
					usage("space "+mount, pct(r["used_bytes"].(uint64), total))
					delete(checks, "filesystems")
				}
				if total := r["inodes"].(uint64); total > 0 {
					usage("inodes "+mount, pct(total-min(total, r["free_inodes"].(uint64)), total))
				}
			}
		}
	}
	if include("raid") {
		if arrays, ok := s.raid()["arrays"].([]result); ok {
			level := 1
			for _, a := range arrays {
				if a["degraded"] == true || a["state"] != "active" {
					level = 3
				}
			}
			record("raid", level, "degraded or inactive array")
		}
	}
	if include("pressure") {
		if p := s.pressureFor(plan.pressure); len(p) > 0 {
			level := 0
			for _, v := range p {
				if some, ok := v.(result)["some"].(result); ok {
					if x, ok := some["avg60"].(float64); ok {
						level = max(level, 1)
						if x >= psi {
							level = 2
						}
					}
				}
			}
			record("pressure", level, fmt.Sprintf("PSI some avg60 >= %.0f%%", psi))
		}
	}
	if include("temperature") {
		if t, err := s.Temperatures(ctx); err == nil {
			level := 0
			for _, v := range t.(result)["temps"].([]result) {
				crit, _ := v["crit"].(float64)
				if crit > 0 {
					level = max(level, 1)
					if v["celsius"].(float64) >= crit {
						level = 3
					}
				}
			}
			record("temperature", level, "sensor reached its critical threshold")
		}
	}
	if include("oom") {
		if data := s.oomEvents(); data != nil {
			if delta, ok := data["oom_kills_delta"].(uint64); ok && delta > 0 {
				record("oom", 3, "recent out-of-memory kills")
				issues[len(issues)-1]["evidence"] = data
			}
		}
	}
	if include("conntrack") {
		if data := s.conntrack(); data != nil {
			usage("conntrack", data["used_percent"].(float64))
		}
	}
	if include("smart") || include("docker") || include("systemd") {
		s.cachedHealth(record, include)
	}
	overall := []string{"unknown", "ok", "warning", "critical"}[worst]
	if worst == 1 {
		for _, v := range checks {
			if v == "unknown" {
				overall = "partial"
				break
			}
		}
	}
	return result{"status": overall, "checks": checks, "issues": issues}, nil
}
