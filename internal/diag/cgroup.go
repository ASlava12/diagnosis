package diag

import (
	"context"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ASlava12/diagnosis/internal/snapshot"
)

func (s *Service) capabilities(ctx context.Context) (any, error) {
	info, err := s.SystemInfo(ctx)
	if err != nil {
		return nil, err
	}
	out := info.(map[string]any)
	v1, v2 := false, false
	for _, line := range strings.Split(s.proc("self/mountinfo"), "\n") {
		_, fs, _ := strings.Cut(line, " - ")
		v1 = v1 || strings.HasPrefix(fs, "cgroup ")
		v2 = v2 || strings.HasPrefix(fs, "cgroup2 ")
	}
	mode := "unknown"
	switch {
	case v1 && v2:
		mode = "hybrid"
	case v1:
		mode = "v1"
	case v2:
		mode = "v2"
	}
	out["cgroup"] = mode
	init := s.proc("1/comm")
	if init == "init" {
		if st := s.status(snapshot.StatusFile); st.Manager == "upstart" || st.Manager == "sysv" {
			init = st.Manager
		}
	}
	out["init"] = init
	maps.Copy(out, s.isolation())
	out["metrics"] = s.metrics()
	return out, nil
}
func (s *Service) isolation() result {
	out := result{"sandbox": s.Sandbox, "landlock": s.Landlock}
	if v := s.sys("fs/selinux/enforce"); v != "" {
		out["selinux_enforce"] = v
	}
	for _, line := range strings.Split(s.proc("self/status"), "\n") {
		k, v, _ := strings.Cut(line, ":")
		switch k {
		case "Uid", "CapEff", "NoNewPrivs", "Seccomp", "Seccomp_filters":
			out[k] = strings.TrimSpace(v)
		}
	}
	label := strings.TrimRight(s.proc("self/attr/current"), "\x00")
	aa := s.proc("self/attr/apparmor/current")
	if aa == "" && (strings.Contains(label, " (") || label == "unconfined") {
		aa = label
	}
	if aa != "" {
		out["apparmor"] = aa
	}
	if strings.Count(label, ":") >= 3 {
		out["selinux_context"] = label
	}
	return out
}

// Probe only conventional controller paths. In hybrid layouts, merge by
// full container ID and prefer the unified controller for duplicate fields.
func (s *Service) dockerGroups() groupScan {
	truncated := false
	rows := map[string]result{}
	for _, mount := range []string{"memory/", "cpu/", "cpuacct/", "cpu,cpuacct/", "cpuacct,cpu/", "pids/", "blkio/", "unified/", ""} {
		for _, driver := range []string{"system.slice", "docker"} {
			parent := filepath.Join(s.BaseSys, "fs/cgroup", mount, driver)
			entries, more, _ := s.FS.readNames(parent, 2048)
			truncated = truncated || more
			scanned := 0
			for _, name := range entries {
				id := name
				if driver == "system.slice" {
					if !strings.HasPrefix(name, "docker-") || !strings.HasSuffix(name, ".scope") {
						continue
					}
					id = name[7 : len(name)-6]
				}
				if !snapshot.ContainerID.MatchString(id) {
					continue
				}
				if scanned >= 512 {
					truncated = true
					break
				}
				scanned++
				row := rows[id]
				if row == nil {
					if len(rows) >= 256 {
						truncated = true
						continue
					}
					row = result{"id": id}
				}
				read := func(file string) string {
					limit := int64(4096)
					if strings.Contains(file, "io.") {
						limit = 64 << 10
					}
					b, err := s.FS.ReadFileLimited(filepath.Join(parent, name, file), limit+1)
					if err != nil || int64(len(b)) > limit {
						return ""
					}
					return strings.TrimSpace(string(b))
				}
				groupCounters(row, mount, read)
				if len(row) > 1 {
					rows[id] = row
				}
			}
		}
	}
	var out []result
	for _, id := range slices.Sorted(maps.Keys(rows)) {
		out = append(out, rows[id])
	}
	return groupScan{out, truncated}
}

type groupScan struct {
	Rows      []result
	Truncated bool
}

func groupCounters(row result, mount string, read func(string) string) {
	var stats []string
	var keys []string
	switch mount {
	case "memory/":
		if v := read("memory.usage_in_bytes"); v != "" {
			row["memory.current"] = v
		}
		if v := read("memory.limit_in_bytes"); v != "" {
			if v == "-1" || parseUint(v) >= 1<<60 {
				v = "max"
			}
			row["memory.max"] = v
		}
		stats = []string{"memory.oom_control"}
	case "cpu/", "cpuacct/", "cpu,cpuacct/", "cpuacct,cpu/":
		if v := read("cpuacct.usage"); v != "" {
			row["usage_usec"] = parseUint(v) / 1000
		}
		if q, p := read("cpu.cfs_quota_us"), read("cpu.cfs_period_us"); q != "" && p != "" {
			if q == "-1" {
				q = "max"
			}
			row["cpu.max"] = q + " " + p
		}
		stats = []string{"cpu.stat"}
	case "pids/":
		keys = []string{"pids.current", "pids.max"}
	case "blkio/":
		ioTotals(row, firstNonEmptyString(read("blkio.throttle.io_service_bytes"), read("blkio.io_service_bytes")))
	default:
		keys = []string{"memory.current", "memory.max", "pids.current", "pids.max", "cpu.max"}
		stats = []string{"cpu.stat", "memory.events"}
		ioTotals(row, read("io.stat"))
	}
	for _, key := range keys {
		if v := read(key); v != "" {
			row[key] = v
		}
	}
	for _, file := range stats {
		for _, line := range strings.Split(read(file), "\n") {
			f := strings.Fields(line)
			if len(f) != 2 {
				continue
			}
			switch f[0] {
			case "usage_usec", "throttled_usec", "oom", "oom_kill":
				row[f[0]] = parseUint(f[1])
			case "throttled_time":
				row["throttled_usec"] = parseUint(f[1]) / 1000
			}
		}
	}
}

func ioTotals(row result, data string) {
	totals := map[string]uint64{}
	for _, line := range strings.Split(data, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || !strings.Contains(f[0], ":") {
			continue
		}
		if len(f) == 3 {
			switch f[1] {
			case "Read":
				totals["rbytes"] += parseUint(f[2])
			case "Write":
				totals["wbytes"] += parseUint(f[2])
			}
		}
		for _, field := range f[1:] {
			if k, v, ok := strings.Cut(field, "="); ok && (k == "rbytes" || k == "wbytes") {
				totals[k] += parseUint(v)
			}
		}
	}
	for k, v := range totals {
		row[k] = v
	}
}
