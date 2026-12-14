package diag

import (
	"context"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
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
		if st := s.status(snapshot.StatusFile); st.Manager == "upstart" || st.Manager == "sysv" || st.Manager == "openrc" {
			init = st.Manager
		}
	}
	out["init"] = init
	maps.Copy(out, s.isolation(s.proc("self/status")))
	out["metrics"] = s.metrics()
	return out, nil
}
func (s *Service) isolation(status string) result {
	out := result{"sandbox": s.Sandbox, "landlock": s.Landlock}
	if v := s.sys("fs/selinux/enforce"); v != "" {
		out["selinux_enforce"] = v
	}
	for line := range strings.SplitSeq(status, "\n") {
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

type controllerRoot struct{ path, kind string }

func (s *Service) controllerRoots() []controllerRoot {
	var roots []controllerRoot
	for line := range strings.SplitSeq(s.proc("self/mountinfo"), "\n") {
		before, after, ok := strings.Cut(line, " - ")
		f, opts := strings.Fields(before), strings.Fields(after)
		if !ok || len(f) < 6 || len(opts) < 3 || !filepath.IsAbs(f[4]) || filepath.Clean(f[4]) != f[4] || strings.Contains(f[4], "\\") {
			continue
		}
		if opts[0] != "cgroup" && opts[0] != "cgroup2" {
			continue
		}
		if s.BaseProc == "/proc" {
			if !isControllerMount(f[4], opts[0]) {
				continue
			}
		} else if !strings.HasPrefix(f[4], s.BaseSys+"/") {
			continue
		}
		if opts[0] == "cgroup2" {
			roots = append(roots, controllerRoot{f[4], ""})
		} else {
			for _, key := range strings.Split(opts[2], ",") {
				switch key {
				case "memory", "cpu", "cpuacct", "pids", "blkio":
					roots = append(roots, controllerRoot{f[4], key + "/"})
				}
			}
		}
		if len(roots) >= 16 {
			break
		}
	}
	if len(roots) == 0 {
		for _, kind := range []string{"memory/", "cpu/", "cpuacct/", "cpu,cpuacct/", "cpuacct,cpu/", "pids/", "blkio/", "unified/", ""} {
			roots = append(roots, controllerRoot{filepath.Join(s.BaseSys, "fs/cgroup", kind), kind})
		}
	}
	// Unified controller values win in a hybrid hierarchy.
	slices.SortStableFunc(roots, func(a, b controllerRoot) int {
		return strings.Compare(strings.TrimPrefix(b.kind, "unified/"), strings.TrimPrefix(a.kind, "unified/"))
	})
	return roots
}

var containerScope = regexp.MustCompile(`^(docker|libpod)-([0-9a-f]{64})(?:\.scope)?$`)
var userGroup = regexp.MustCompile(`^(user-[0-9]+\.slice|user@[0-9]+\.service|libpod-pod-[a-f0-9]{64}\.slice)$`)

func (s *Service) dockerGroups() groupScan {
	scan := groupScan{}
	rows := map[string]result{}
	budget := 256
	for _, mount := range s.controllerRoots() {
		if budget <= 0 {
			scan.Truncated = true
			break
		}
		fs := NewSafeFS(mount.path)
		// In fixtures keep all symlink resolution inside the original safe root.
		if s.BaseProc != "/proc" || strings.HasPrefix(mount.path, "/sys/") {
			fs = s.FS
		}
		dirs := []string{mount.path}
		for len(dirs) > 0 && budget > 0 {
			parent := dirs[0]
			dirs = dirs[1:]
			budget--
			entries, more, _ := fs.readNames(parent, 2048)
			scan.Truncated = scan.Truncated || more
			for _, name := range entries {
				var id, engine string
				if m := containerScope.FindStringSubmatch(name); m != nil {
					engine, id = m[1], m[2]
					if engine == "libpod" {
						engine = "podman"
					}
				} else if filepath.Base(parent) == "docker" && snapshot.ContainerID.MatchString(name) {
					id, engine = name, "docker"
				} else {
					if name == "docker" || name == "system.slice" || name == "user.slice" || name == "app.slice" || name == "docker.service" || name == "libpod_parent" || name == "machine.slice" || userGroup.MatchString(name) {
						if len(dirs) < budget {
							dirs = append(dirs, filepath.Join(parent, name))
						} else {
							scan.Truncated = true
						}
					}
					continue
				}
				row := rows[id]
				if row == nil {
					if len(rows) >= 256 {
						scan.Truncated = true
						continue
					}
					row = result{"id": id}
				}
				read := func(file string) string {
					limit := int64(4096)
					if strings.Contains(file, "io.") {
						limit = 64 << 10
					}
					b, err := fs.ReadFileLimited(filepath.Join(parent, name, file), limit+1)
					if err != nil {
						return ""
					}
					if int64(len(b)) > limit {
						scan.Truncated = true
						return ""
					}
					return strings.TrimSpace(string(b))
				}
				groupCounters(row, mount.kind, read)
				if len(row) <= 1 {
					continue
				}
				row["runtime"] = engine
				if strings.Contains(parent, "/user.slice/") {
					row["user_slice"] = true
				}
				if scan.pidCount >= 1024 {
					scan.Truncated = true
				}
				if _, ok := row["pids"]; !ok && scan.pidCount < 1024 {
					var ids []int
					for pid := range strings.SplitSeq(read("cgroup.procs"), "\n") {
						if n, e := strconv.ParseUint(pid, 10, 31); e == nil && n > 0 {
							if len(ids) >= 64 || scan.pidCount >= 1024 {
								scan.Truncated = true
								break
							}
							ids = append(ids, int(n))
							scan.pidCount++
						}
					}
					if len(ids) > 0 {
						row["pids"] = ids
					}
				}
				rows[id] = row
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(rows)) {
		row := rows[id]
		var unlimited []string
		for _, key := range []string{"memory.max", "pids.max", "cpu.max"} {
			if v, _ := row[key].(string); v == "max" || strings.HasPrefix(v, "max ") {
				unlimited = append(unlimited, key)
			}
		}
		if len(unlimited) > 0 {
			row["unlimited"] = unlimited
		}
		scan.Rows = append(scan.Rows, row)
	}
	return scan
}

type groupScan struct {
	Rows      []result
	Truncated bool
	pidCount  int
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
		ioLimits(row, read, true)
		ioTotals(row, firstNonEmptyString(read("blkio.throttle.io_service_bytes"), read("blkio.io_service_bytes")))
	default:
		keys = []string{"memory.current", "memory.max", "pids.current", "pids.max", "cpu.max"}
		stats = []string{"cpu.stat", "memory.events"}
		ioLimits(row, read, false)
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

var majorMinor = regexp.MustCompile(`^[0-9]+:[0-9]+$`)

func ioLimits(row result, read func(string) string, legacy bool) {
	limits := map[string]result{}
	parse := func(data, key string) {
		for line := range strings.SplitSeq(data, "\n") {
			f := strings.Fields(line)
			if len(f) < 2 || !majorMinor.MatchString(f[0]) {
				continue
			}
			dev := f[0]
			if len(limits) >= 16 && limits[dev] == nil {
				row["io_limits_truncated"] = true
				continue
			}
			for _, pair := range f[1:] {
				k, v, _ := strings.Cut(pair, "=")
				if key != "" {
					k, v = key, pair
				}
				switch k {
				case "rbps", "wbps", "riops", "wiops":
				default:
					continue
				}
				if _, err := strconv.ParseUint(v, 10, 64); err != nil && v != "max" {
					continue
				}
				if limits[dev] == nil {
					limits[dev] = result{}
				}
				limits[dev][k] = v
			}
		}
	}
	if legacy {
		for _, op := range []string{"read", "write"} {
			for _, unit := range []string{"bps", "iops"} {
				parse(read("blkio.throttle."+op+"_"+unit+"_device"), op[:1]+unit)
			}
		}
	} else {
		parse(read("io.max"), "")
	}
	if len(limits) > 0 {
		row["io_limits"] = limits
	}
}
