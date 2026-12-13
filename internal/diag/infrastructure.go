package diag

import (
	"context"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/ASlava12/diagnosis/internal/snapshot"
)

func (s *Service) infrastructure(request string) map[string]handler {
	out := map[string]handler{}
	if s.FS == nil {
		return out
	}
	for name, fn := range map[string]func() result{
		"get_bonding_status":     func() result { return s.linkGroups(true) },
		"get_bridge_status":      func() result { return s.linkGroups(false) },
		"get_network_saturation": s.saturation, "get_tcp_retransmissions": s.retransmissions, "get_socket_pressure": s.socketPressure,
		"get_multipath_status": s.multipath, "get_btrfs_status": s.btrfs,
		"get_virtualization": s.virtualization, "get_hugepages": s.hugepages, "get_numa_balance": s.numaBalance,
		"get_balloon_memory": s.balloonMemory, "get_cpu_steal": s.cpuSteal,
		"get_raid_rebuild": s.raidRebuild, "get_disk_queue": s.diskQueue, "get_inode_exhaustion": s.inodeExhaustion,
	} {
		if request != "" && name != request {
			continue
		}
		if data := fn(); len(data) > 0 {
			out[name] = simple(func(context.Context) (any, error) { return data, nil })
		}
	}
	return out
}

func (s *Service) virtualization() result {
	dmi := strings.ToLower(s.sys("devices/virtual/dmi/id/sys_vendor") + " " + s.sys("devices/virtual/dmi/id/product_name"))
	for _, vendor := range []string{"vmware", "virtualbox", "kvm", "qemu", "xen", "bochs", "amazon ec2", "google compute engine", "microsoft corporation virtual machine", "parallels", "bhyve"} {
		if strings.Contains(dmi, vendor) {
			return result{"guest": true, "detected": vendor, "source": "dmi"}
		}
	}
	if strings.TrimSpace(s.sys("hypervisor/type")) == "xen" {
		return result{"guest": true, "detected": "xen", "source": "sysfs"}
	}
	for line := range strings.SplitSeq(s.proc("cpuinfo"), "\n") {
		key, value, _ := strings.Cut(line, ":")
		if strings.TrimSpace(key) == "flags" && strings.Contains(" "+value+" ", " hypervisor ") {
			return result{"guest": true, "source": "cpu_flag"}
		}
	}
	return nil
}

func numbers(data string, fields map[string]string) result {
	out := result{}
	for line := range strings.SplitSeq(data, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		if key, ok := fields[strings.TrimSuffix(f[0], ":")]; ok {
			if n, e := strconv.ParseUint(f[1], 10, 64); e == nil {
				out[key] = n
			}
		}
	}
	return out
}
func (s *Service) hugepages() result {
	return numbers(s.proc("meminfo"), map[string]string{
		"HugePages_Total": "total", "HugePages_Free": "free", "HugePages_Rsvd": "reserved", "HugePages_Surp": "surplus",
		"Hugepagesize": "page_kib", "Hugetlb": "hugetlb_kib", "AnonHugePages": "anonymous_huge_kib", "ShmemHugePages": "shmem_huge_kib"})
}
func (s *Service) balloonMemory() result {
	return numbers(s.proc("vmstat"), map[string]string{"balloon_inflate": "inflate_pages_total", "balloon_deflate": "deflate_pages_total", "balloon_migrate": "migrate_pages_total"})
}

var nodeName = regexp.MustCompile(`^node[0-9]+$`)

func (s *Service) numaBalance() result {
	const base = "devices/system/node"
	names, more, _ := s.FS.readNames(filepath.Join(s.BaseSys, base), 256)
	var rows []result
	for _, name := range names {
		if !nodeName.MatchString(name) {
			continue
		}
		row := numbers(s.sys(base+"/"+name+"/numastat"), map[string]string{"numa_hit": "hits", "numa_miss": "misses", "numa_foreign": "foreign", "local_node": "local", "other_node": "other"})
		if len(row) == 0 {
			continue
		}
		row["node"] = name
		hits, h := row["hits"].(uint64)
		misses, m := row["misses"].(uint64)
		if h && m && hits+misses > 0 {
			row["miss_percent"] = pct(misses, hits+misses)
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return nil
	}
	return result{"nodes": rows, "truncated": more, "window": "since_boot"}
}

func (s *Service) cpuSteal() result {
	line, _, _ := strings.Cut(s.proc("stat"), "\n")
	f := strings.Fields(line)
	if len(f) < 9 || f[0] != "cpu" {
		return nil
	}
	var total, steal uint64
	for _, n := range f[1:9] {
		v, err := strconv.ParseUint(n, 10, 64)
		if err != nil {
			return nil
		}
		total += v
		steal = v
	}
	if total == 0 {
		return nil
	}
	return result{"steal_ticks": steal, "steal_percent": pct(steal, total), "window": "since_boot"}
}

func (s *Service) diskQueue() result {
	var rows []result
	for line := range strings.SplitSeq(s.proc("diskstats"), "\n") {
		f := strings.Fields(line)
		if len(f) < 14 || !snapshot.BlockName(f[2]) {
			continue
		}
		n, err := strconv.ParseUint(f[11], 10, 64)
		if err != nil {
			continue
		}
		if len(rows) == 256 {
			return result{"disks": rows, "truncated": true}
		}
		rows = append(rows, result{"device": f[2], "in_flight": n})
	}
	if len(rows) == 0 {
		return nil
	}
	return result{"disks": rows}
}

var rebuildLine = regexp.MustCompile(`\b(recovery|resync|reshape|check|repair)\s*=\s*([0-9]+(?:\.[0-9]+)?)%`)

func (s *Service) raidRebuild() result {
	var rows []result
	var name string
	for line := range strings.SplitSeq(s.proc("mdstat"), "\n") {
		if m := mdArray.FindStringSubmatch(line); m != nil {
			name = m[1]
			continue
		}
		if name == "" {
			continue
		}
		if m := rebuildLine.FindStringSubmatch(line); m != nil {
			if n, e := strconv.ParseFloat(m[2], 64); e == nil && n <= 100 {
				rows = append(rows, result{"device": name, "operation": m[1], "progress_percent": n})
			}
			name = ""
			if len(rows) == 128 {
				break
			}
		}
	}
	if len(rows) == 0 {
		return nil
	}
	return result{"arrays": rows}
}

func (s *Service) inodeExhaustion() result {
	raw, err := s.inodes(context.Background(), nil)
	if err != nil {
		return nil
	}
	warning, critical := s.Warning, s.Critical
	if warning <= 0 {
		warning = 90
	}
	if critical <= 0 {
		critical = 97
	}
	var rows []result
	for _, row := range raw.(result)["filesystems"].([]result) {
		total, free := row["inodes"].(uint64), row["free_inodes"].(uint64)
		if total == 0 || free > total {
			continue
		}
		used := pct(total-free, total)
		state := "ok"
		if used >= warning {
			state = "warning"
		}
		if used >= critical {
			state = "critical"
		}
		row["used_percent"] = used
		row["status"] = state
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return nil
	}
	return result{"filesystems": rows, "warning_percent": warning, "critical_percent": critical}
}
