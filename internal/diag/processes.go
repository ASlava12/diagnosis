package diag

import (
	"context"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ProcessInfo is one row returned by list_processes.
type ProcessInfo struct {
	PID          int     `json:"pid"`
	Name         string  `json:"name"`
	State        string  `json:"state"`
	User         string  `json:"user,omitempty"`
	Cmdline      string  `json:"cmdline"`
	PPID         int     `json:"ppid"`
	Threads      int     `json:"threads"`
	RSSKB        uint64  `json:"rss_kb"`
	UTime        uint64  `json:"utime"`
	STime        uint64  `json:"stime"`
	StartTime    uint64  `json:"start_time"`
	Nice         int     `json:"nice"`
	CPUPercent   float64 `json:"cpu_percent"`
	ETimeSeconds float64 `json:"etime_seconds,omitempty"`
}

// ListProcesses reads /proc/<pid> entries and applies filters and sorting.
func (s *Service) ListProcesses(ctx context.Context, rawArgs map[string]any) (any, error) {
	args := normalizeArgs(rawArgs)
	limit := getInt(args, "limit", 100)
	sampleMS := getInt(args, "sample_ms", 250)
	sortBy := getString(args, "sort_by")
	where := mapAnyValue(args["where"])

	entries, err := s.FS.ReadDir(s.BaseProc)
	if err != nil {
		return nil, err
	}
	hz := float64(s.clockTicksPerSec())
	uptimeSeconds := s.uptimeSeconds()
	maxScan := s.maxProcessScan()
	procs := make([]ProcessInfo, 0, minInt(len(entries), 1024))
	scanned := 0
	truncated := false
	for _, name := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		pid, err := strconv.Atoi(name)
		if err != nil || pid <= 0 {
			continue
		}
		if maxScan > 0 && scanned >= maxScan {
			truncated = true
			break
		}
		scanned++
		proc := s.readProcess(ctx, pid, hz, uptimeSeconds)
		if proc.PID == 0 {
			continue
		}
		if !matchesFilter(processToMap(proc), where) {
			continue
		}
		procs = append(procs, proc)
	}

	sampleLimit := s.maxCPUSample()
	if sampleMS > 0 && sampleLimit > 0 && len(procs) > 0 {
		sortProcesses(procs, "cpu", "desc")
		if sampleLimit > len(procs) {
			sampleLimit = len(procs)
		}
		s.sampleCPU(ctx, procs[:sampleLimit], sampleMS, hz)
	}

	sortProcesses(procs, sortBy, getString(args, "order"))

	max := minInt(limit, s.Limits.MaxResultItems)
	if max > 0 && len(procs) > max {
		procs = procs[:max]
	}

	return map[string]any{
		"count":               len(procs),
		"scanned":             scanned,
		"scan_limit":          maxScan,
		"scan_truncated":      truncated,
		"sample_limit":        sampleLimit,
		"procs":               procs,
		"clock_ticks_per_sec": int64(hz),
	}, nil
}

func processToMap(p ProcessInfo) map[string]any {
	return map[string]any{
		"pid":           p.PID,
		"name":          p.Name,
		"state":         p.State,
		"user":          p.User,
		"cmdline":       p.Cmdline,
		"ppid":          p.PPID,
		"threads":       p.Threads,
		"rss_kb":        p.RSSKB,
		"utime":         p.UTime,
		"stime":         p.STime,
		"cpu_percent":   p.CPUPercent,
		"etime_seconds": p.ETimeSeconds,
		"start_time":    p.StartTime,
		"nice":          p.Nice,
	}
}

func mapAnyValue(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func (s *Service) readProcess(ctx context.Context, pid int, hz float64, uptimeSeconds float64) ProcessInfo {
	if err := ctx.Err(); err != nil {
		return ProcessInfo{}
	}
	procDir := filepath.Join(s.BaseProc, strconv.Itoa(pid))
	p := ProcessInfo{PID: pid}

	stat := s.readTrim(filepath.Join(procDir, "stat"))
	if stat == "" {
		return ProcessInfo{}
	}
	fields := fieldsAfterComm(stat)
	if open := strings.IndexByte(stat, '('); open >= 0 {
		if close := strings.LastIndexByte(stat, ')'); close > open {
			p.Name = stat[open+1 : close]
		}
	}
	if len(fields) > 0 {
		p.State = fields[0]
	}
	if len(fields) > 1 {
		p.PPID = int(parseUint(fields[1]))
	}
	if len(fields) > 12 {
		p.UTime = parseUint(fields[11])
		p.STime = parseUint(fields[12])
	}
	if len(fields) > 16 {
		p.Nice = int(parseInt(fields[16]))
	}
	if len(fields) > 17 {
		p.Threads = int(parseUint(fields[17]))
	}
	if len(fields) > 19 {
		p.StartTime = parseUint(fields[19])
	}
	if len(fields) > 21 {
		p.RSSKB = parseUint(fields[21]) * uint64(pageSizeKB())
	}

	status := s.readTrim(filepath.Join(procDir, "status"))
	if status != "" {
		for _, line := range strings.Split(status, "\n") {
			key, value, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			value = strings.TrimSpace(value)
			switch strings.ToLower(strings.TrimSpace(key)) {
			case "name":
				if p.Name == "" {
					p.Name = value
				}
			case "state":
				if p.State == "" {
					p.State = firstRune(value)
				}
			case "vmrss":
				if p.RSSKB == 0 {
					p.RSSKB = parseFirstUint(value)
				}
			case "threads":
				if p.Threads == 0 {
					p.Threads = int(parseUint(value))
				}
			}
		}
		uid := strings.Fields(parseUidFromStatus(status))
		if len(uid) > 0 {
			p.User = s.usernameForUID(uid[0])
		}
	}

	p.Cmdline = strings.ReplaceAll(s.readTrim(filepath.Join(procDir, "cmdline")), "\x00", " ")
	if p.Cmdline == "" {
		if p.Name != "" {
			p.Cmdline = "[" + p.Name + "]"
		} else {
			p.Cmdline = "[unknown]"
		}
	}

	if p.StartTime > 0 && hz > 0 && uptimeSeconds > 0 {
		elapsed := uptimeSeconds - float64(p.StartTime)/hz
		if elapsed > 0 {
			p.ETimeSeconds = elapsed
		}
	}
	return p
}

func parseUidFromStatus(status string) string {
	for _, line := range strings.Split(status, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok || !strings.EqualFold(strings.TrimSpace(key), "Uid") {
			continue
		}
		fields := strings.Fields(value)
		if len(fields) > 0 {
			return fields[0]
		}
	}
	return ""
}

func (s *Service) usernameForUID(uid string) string {
	uid = strings.TrimSpace(uid)
	if uid == "" {
		return ""
	}
	if uid == "0" {
		return "root"
	}
	if s.FS != nil {
		data, err := s.FS.ReadFileLimited(filepath.Join(s.BaseEtc, "passwd"), 1<<20)
		if err == nil {
			if name := usernameFromPasswd(string(data), uid); name != "" {
				return name
			}
		}
	}
	return uid
}

func usernameFromPasswd(data, uid string) string {
	uid = strings.TrimSpace(uid)
	if uid == "" {
		return ""
	}
	for _, line := range strings.Split(data, "\n") {
		parts := strings.Split(line, ":")
		if len(parts) < 4 {
			continue
		}
		if parts[2] == uid {
			return parts[0]
		}
	}
	return ""
}

func firstRune(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	return string([]rune(s)[0])
}

func pageSizeKB() int64 {
	return 4
}

func sortProcesses(procs []ProcessInfo, sortBy, order string) {
	rev := strings.EqualFold(order, "desc")
	sort.SliceStable(procs, func(i, j int) bool {
		switch strings.ToLower(sortBy) {
		case "pid":
			if rev {
				return procs[i].PID > procs[j].PID
			}
			return procs[i].PID < procs[j].PID
		case "name", "comm":
			if rev {
				return procs[i].Name > procs[j].Name
			}
			return procs[i].Name < procs[j].Name
		case "state":
			if rev {
				return procs[i].State > procs[j].State
			}
			return procs[i].State < procs[j].State
		case "user":
			if rev {
				return procs[i].User > procs[j].User
			}
			return procs[i].User < procs[j].User
		case "mem", "rss", "rss_kb":
			if rev {
				return procs[i].RSSKB > procs[j].RSSKB
			}
			return procs[i].RSSKB < procs[j].RSSKB
		case "threads":
			if rev {
				return procs[i].Threads > procs[j].Threads
			}
			return procs[i].Threads < procs[j].Threads
		case "time", "cpu", "utime", "stime":
			ti := procs[i].UTime + procs[i].STime
			tj := procs[j].UTime + procs[j].STime
			if rev {
				return ti > tj
			}
			return ti < tj
		case "cpu_percent":
			if rev {
				return procs[i].CPUPercent > procs[j].CPUPercent
			}
			return procs[i].CPUPercent < procs[j].CPUPercent
		case "etime", "age", "start":
			if rev {
				return procs[i].ETimeSeconds > procs[j].ETimeSeconds
			}
			return procs[i].ETimeSeconds < procs[j].ETimeSeconds
		default:
			return false
		}
	})
}

func (s *Service) uptimeSeconds() float64 {
	line := s.readTrim(filepath.Join(s.BaseProc, "uptime"))
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return 0
	}
	return parseFloat(fields[0])
}

func (s *Service) sampleCPU(ctx context.Context, procs []ProcessInfo, sampleMS int, hz float64) {
	if hz <= 0 {
		hz = 100
	}
	if sampleMS <= 0 {
		return
	}
	before := make([]uint64, len(procs))
	for i, p := range procs {
		before[i] = p.UTime + p.STime
	}
	timer := time.NewTimer(time.Duration(sampleMS) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-timer.C:
	}
	for i, p := range procs {
		stat := s.readTrim(filepath.Join(s.BaseProc, strconv.Itoa(p.PID), "stat"))
		fields := fieldsAfterComm(stat)
		if len(fields) <= 12 {
			continue
		}
		ut := parseUint(fields[11])
		st := parseUint(fields[12])
		total := ut + st
		if total > before[i] {
			delta := total - before[i]
			procs[i].UTime = ut
			procs[i].STime = st
			procs[i].CPUPercent = float64(delta) / hz / float64(sampleMS) * 100000
		}
	}
}

func fieldsAfterComm(stat string) []string {
	open := strings.IndexByte(stat, '(')
	if open < 0 {
		return nil
	}
	close := strings.LastIndexByte(stat, ')')
	if close <= open {
		return nil
	}
	return strings.Fields(stat[close+1:])
}

func (s *Service) maxProcessScan() int {
	if s != nil && s.Limits.MaxProcessScan > 0 {
		return s.Limits.MaxProcessScan
	}
	return 5000
}

func (s *Service) maxCPUSample() int {
	if s != nil && s.Limits.MaxCPUSample > 0 {
		return s.Limits.MaxCPUSample
	}
	return 200
}
