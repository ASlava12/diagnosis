package diag

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ASlava12/diagnosis/internal/snapshot"
)

func (s *Service) advanced(request string) map[string]handler {
	out := map[string]handler{}
	if s.FS == nil {
		return out
	}
	for name, fn := range map[string]func() result{
		"get_oom_events": s.oomEvents, "get_cpu_throttling": s.throttling, "get_memory_fragmentation": s.fragmentation,
		"get_network_errors": s.networkErrors, "get_conntrack_usage": s.conntrack, "get_disk_latency": s.latency,
		"get_filesystem_errors": s.fsErrors,
		"get_kernel_taint":      func() result { return s.counter("sys/kernel/tainted", "mask") },
		"get_entropy":           func() result { return s.counter("sys/kernel/random/entropy_avail", "available_bits") },
	} {
		if request != "" && name != request {
			continue
		}
		if data := fn(); len(data) > 0 {
			out[name] = simple(func(context.Context) (any, error) { return data, nil })
		}
	}
	for name, state := range map[string]string{"get_blocked_processes": "D", "get_zombie_processes": "Z"} {
		if (request == "" || request == name) && s.proc("self/stat") != "" {
			out[name] = simple(func(ctx context.Context) (any, error) {
				return s.cached(ctx, name, nil, func(ctx context.Context, _ result) (any, error) {
					return s.ListProcesses(ctx, result{"where": result{"state": state}, "sample_ms": 0})
				})
			})
		}
	}
	return out
}

func (s *Service) counter(path, key string) result {
	n, e := strconv.ParseUint(s.proc(path), 10, 64)
	if e != nil {
		return nil
	}
	return result{key: n}
}

func (s *Service) oomEvents() result {
	n, ok := s.swapStats()["oom_kill"].(uint64)
	if !ok {
		return nil
	}
	out := result{"oom_kills_total": n}
	if r := s.history; r != nil {
		r.Lock()
		defer r.Unlock()
		if r.count >= 2 {
			p := r.points[(r.next+len(r.points)-2)%len(r.points)]
			if p.OOMPlusOne != 0 && n >= p.OOMPlusOne-1 {
				out["oom_kills_delta"] = n - (p.OOMPlusOne - 1)
				out["window_seconds"] = time.Now().Unix() - p.Time
			}
		}
	}
	return out
}
func (s *Service) throttling() result {
	out := result{}
	for _, mount := range []string{"", "unified/", "cpu/", "cpu,cpuacct/", "cpuacct,cpu/"} {
		for _, line := range strings.Split(s.sys("fs/cgroup/"+mount+"cpu.stat"), "\n") {
			f := strings.Fields(line)
			if len(f) != 2 {
				continue
			}
			switch f[0] {
			case "nr_periods", "nr_throttled", "throttled_usec":
				out[f[0]] = parseUint(f[1])
			case "throttled_time":
				out["throttled_usec"] = parseUint(f[1]) / 1000
			}
		}
		if len(out) > 0 {
			break
		}
	}
	return out
}

func (s *Service) fragmentation() result {
	var zones []result
	for _, line := range strings.Split(s.proc("buddyinfo"), "\n") {
		f := strings.Fields(line)
		if len(f) < 5 || f[0] != "Node" || f[2] != "zone" || !snapshot.Label.MatchString(f[3]) {
			continue
		}
		var counts []uint64
		for _, v := range f[4:min(len(f), 36)] {
			counts = append(counts, parseUint(v))
		}
		zones = append(zones, result{"node": parseUint(strings.TrimSuffix(f[1], ",")), "zone": f[3], "free_blocks_by_order": counts})
		if len(zones) == 256 {
			break
		}
	}
	if len(zones) == 0 {
		return nil
	}
	return result{"zones": zones}
}

func (s *Service) networkErrors() result {
	out := result{}
	for _, line := range strings.Split(s.proc("net/dev"), "\n") {
		_, data, ok := strings.Cut(line, ":")
		f := strings.Fields(data)
		if !ok || len(f) < 16 {
			continue
		}
		for i, key := range map[int]string{2: "rx_errors", 3: "rx_drops", 10: "tx_errors", 11: "tx_drops"} {
			n, _ := out[key].(uint64)
			out[key] = n + parseUint(f[i])
		}
	}
	if v, ok := s.tcpStats()["RetransSegs"]; ok {
		out["tcp_retransmits"] = v
	}
	return out
}

func (s *Service) conntrack() result {
	const base = "sys/net/netfilter/nf_conntrack_"
	n, ok := s.counter(base+"count", "entries")["entries"].(uint64)
	m := parseUint(s.proc(base + "max"))
	if !ok || m == 0 {
		return nil
	}
	return result{"entries": n, "max": m, "used_percent": pct(n, m)}
}

func (s *Service) latency() result {
	var disks []result
	for _, line := range strings.Split(s.proc("diskstats"), "\n") {
		f := strings.Fields(line)
		if len(f) < 14 || !snapshot.BlockName(f[2]) {
			continue
		}
		row := result{"device": f[2]}
		if n := parseUint(f[3]); n > 0 {
			row["read_ms"] = float64(parseUint(f[6])) / float64(n)
		}
		if n := parseUint(f[7]); n > 0 {
			row["write_ms"] = float64(parseUint(f[10])) / float64(n)
		}
		if len(row) > 1 {
			disks = append(disks, row)
		}
		if len(disks) == 256 {
			break
		}
	}
	if len(disks) == 0 {
		return nil
	}
	return result{"disks": disks, "window": "since_device_creation"}
}
func (s *Service) fsErrors() result {
	out := result{}
	names, _ := s.FS.ReadDir(filepath.Join(s.BaseSys, "fs/ext4"))
	for _, dev := range names[:min(len(names), 256)] {
		if !snapshot.Label.MatchString(dev) {
			continue
		}
		if n, err := strconv.ParseUint(s.sys("fs/ext4/"+dev+"/errors_count"), 10, 64); err == nil {
			out[dev] = n
		}
	}
	if len(out) == 0 {
		return nil
	}
	return result{"ext4_errors": out}
}

func recommendation(name string) string {
	kind, _, _ := strings.Cut(name, " ")
	switch kind {
	case "memory", "oom":
		return "Inspect process RSS, swap activity and memory pressure."
	case "space", "inodes":
		return "Check allocation and inode use on the affected mount."
	case "pressure":
		return "Compare CPU, memory and IO stalls with the workload."
	case "temperature":
		return "Inspect cooling and compare sensor readings with hardware limits."
	case "raid", "smart":
		return "Check array members, disk health and backup status."
	case "systemd":
		return "Review failed units and their restart counters."
	case "docker":
		return "Check container health, restart counts and memory limits."
	case "conntrack":
		return "Compare active connections with the connection tracking limit."
	default:
		return "Review the affected resource and its recent counters."
	}
}
