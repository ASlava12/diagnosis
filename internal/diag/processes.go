package diag

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ProcessInfo is one row returned by list_processes.
type ProcessInfo struct {
	PID          int     `json:"pid"`
	Name         string  `json:"name"`
	State        string  `json:"state"`
	User         string  `json:"user,omitempty"`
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
	if limit <= 0 {
		limit = 100
	}
	sampleMS := min(2000, getInt(args, "sample_ms", 250))
	sortBy := getString(args, "sort_by")
	where := mapAnyValue(args["where"])

	root, rel, err := s.FS.root(s.BaseProc)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	maxScan := s.maxProcessScan()
	pids, truncated, err := processIDs(ctx, root, rel, maxScan)
	if err != nil {
		return nil, err
	}
	buf := processBuffers.Get().(*[8192]byte)
	defer func() { clear(buf[:]); processBuffers.Put(buf) }()
	scan := processScan{root: root, rel: rel, users: s.processUsers(), buf: buf}
	hz := float64(s.clockTicksPerSec())
	uptimeSeconds := s.uptimeSeconds()
	procs := make([]ProcessInfo, 0, len(pids))
	scanned := 0
	for _, pid := range pids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		scanned++
		proc := scan.readProcess(ctx, pid, hz, uptimeSeconds)
		if proc.PID == 0 {
			continue
		}
		if len(where) > 0 && !matchesFilter(processToMap(proc), where) {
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
		scan.sampleCPU(ctx, procs[:sampleLimit], sampleMS, hz)
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sortProcesses(procs, sortBy, getString(args, "order"))

	max := minInt(limit, s.Limits.MaxResultItems)
	if max > 0 && len(procs) > max {
		procs = slices.Clone(procs[:max])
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

// Keep directory reads bounded even if the host has millions of tasks.
func processIDs(ctx context.Context, root *os.Root, rel string, limit int) ([]int, bool, error) {
	dir, err := root.Open(rel)
	if err != nil {
		return nil, false, err
	}
	defer dir.Close()
	var ids []int
	for {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		names, err := dir.Readdirnames(128)
		for _, name := range names {
			if len(name) == 0 || name[0] < '0' || name[0] > '9' {
				continue
			}
			pid, e := strconv.Atoi(name)
			if e != nil || pid <= 0 {
				continue
			}
			if len(ids) == limit {
				return ids, true, nil
			}
			ids = append(ids, pid)
		}
		if err == io.EOF {
			return ids, false, nil
		}
		if err != nil {
			return nil, false, err
		}
	}
}

var processBuffers = sync.Pool{New: func() any { return new([8192]byte) }}

type processScan struct {
	root  *os.Root
	rel   string
	users map[string]string
	buf   *[8192]byte
}

// read returns a view into the scan buffer, valid until the next read.
func (s *processScan) read(pid int, file string) []byte {
	f, err := s.root.Open(filepath.Join(s.rel, strconv.Itoa(pid), file))
	if err != nil {
		return nil
	}
	defer f.Close()
	n, err := io.ReadFull(f, s.buf[:])
	if err != nil && err != io.ErrUnexpectedEOF {
		return nil
	}
	return bytes.TrimSpace(s.buf[:n])
}

func (s *processScan) readProcess(ctx context.Context, pid int, hz float64, uptimeSeconds float64) ProcessInfo {
	if err := ctx.Err(); err != nil {
		return ProcessInfo{}
	}

	p := ProcessInfo{PID: pid}

	stat := string(s.read(pid, "stat"))
	if stat == "" {
		return ProcessInfo{}
	}
	var storage [22]string
	fields := fieldsAfterComm(stat, &storage)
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

	status := s.read(pid, "status")
	for line := range bytes.Lines(status) {
		key, value, ok := bytes.Cut(line, []byte(":"))
		if !ok {
			continue
		}
		value = bytes.TrimSpace(value)
		key = bytes.TrimSpace(key)
		switch {
		case bytes.EqualFold(key, []byte("Uid")):
			for uid := range bytes.FieldsSeq(value) {
				p.User = s.users[string(uid)]
				if p.User == "" {
					p.User = string(uid)
				}
				break
			}
		case p.Name == "" && bytes.EqualFold(key, []byte("Name")):
			p.Name = string(value)
		case p.State == "" && bytes.EqualFold(key, []byte("State")):
			p.State = firstRune(string(value))
		case p.RSSKB == 0 && bytes.EqualFold(key, []byte("VmRSS")):
			p.RSSKB = parseFirstUint(string(value))
		case p.Threads == 0 && bytes.EqualFold(key, []byte("Threads")):
			p.Threads = int(parseUint(string(value)))
		}
	}
	if p.StartTime > 0 && hz > 0 && uptimeSeconds > 0 {
		elapsed := uptimeSeconds - float64(p.StartTime)/hz
		if elapsed > 0 {
			p.ETimeSeconds = elapsed
		}
	}
	// Do not retain the full stat, status or passwd buffers in cached rows.
	p.Name = strings.Clone(safeLabel(p.Name))
	p.User = strings.Clone(safeLabel(p.User))
	p.State = strings.Clone(firstRune(p.State))
	return p
}

func (s *Service) processUsers() map[string]string {
	users := map[string]string{"0": "root"}
	b, err := s.FS.ReadFileLimited(filepath.Join(s.BaseEtc, "passwd"), 1<<20)
	if err != nil {
		return users
	}
	for line := range strings.SplitSeq(string(b), "\n") {
		if len(users) >= 16384 {
			break
		}
		name, rest, _ := strings.Cut(line, ":")
		_, rest, _ = strings.Cut(rest, ":")
		if uid, _, ok := strings.Cut(rest, ":"); ok && users[uid] == "" {
			users[uid] = name
		}
	}
	return users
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

func (s *processScan) sampleCPU(ctx context.Context, procs []ProcessInfo, sampleMS int, hz float64) {
	if hz <= 0 {
		hz = 100
	}
	if sampleMS <= 0 {
		return
	}
	timer := time.NewTimer(time.Duration(sampleMS) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-timer.C:
	}
	for i, p := range procs {
		if ctx.Err() != nil {
			return
		}
		stat := string(s.read(p.PID, "stat"))
		var storage [22]string
		fields := fieldsAfterComm(stat, &storage)
		if len(fields) <= 19 || parseUint(fields[19]) != p.StartTime {
			continue
		}
		ut := parseUint(fields[11])
		st := parseUint(fields[12])
		total := ut + st
		if before := p.UTime + p.STime; total > before {
			delta := total - before
			procs[i].UTime = ut
			procs[i].STime = st
			procs[i].CPUPercent = float64(delta) / hz / float64(sampleMS) * 100000
		}
	}
}

func fieldsAfterComm(stat string, storage *[22]string) []string {
	open := strings.IndexByte(stat, '(')
	if open < 0 {
		return nil
	}
	close := strings.LastIndexByte(stat, ')')
	if close <= open {
		return nil
	}
	// The last field used is RSS. Ignore the remaining counters.
	fields := storage[:0]
	for field := range strings.FieldsSeq(stat[close+1:]) {
		fields = append(fields, field)
		if len(fields) == len(storage) {
			break
		}
	}
	return fields
}

func (s *Service) maxProcessScan() int {
	if s != nil && s.Limits.MaxProcessScan > 0 {
		return min(10000, s.Limits.MaxProcessScan)
	}
	return 5000
}

func (s *Service) maxCPUSample() int {
	if s != nil && s.Limits.MaxCPUSample > 0 {
		return s.Limits.MaxCPUSample
	}
	return 200
}
