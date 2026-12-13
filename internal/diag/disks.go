package diag

import (
	"bufio"
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// ListDisks enumerates block devices from /proc/partitions and /sys/block.
func (s *Service) ListDisks(ctx context.Context) (any, error) {
	disks := map[string]map[string]any{}

	data, err := s.FS.ReadFile(filepath.Join(s.BaseProc, "partitions"))
	if err == nil {
		sc := bufio.NewScanner(strings.NewReader(strings.ToValidUTF8(string(data), "\ufffd")))
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "major") {
				continue
			}
			fields := strings.Fields(line)
			if len(fields) < 4 {
				continue
			}
			name := fields[3]
			sizeKB := parseUint(fields[2]) * 1024
			disks[name] = map[string]any{
				"name":       name,
				"size_bytes": sizeKB,
				"major":      fields[0],
				"minor":      fields[1],
			}
		}
	}

	blockDir := filepath.Join(s.BaseSys, "block")
	if entries, err := s.FS.ReadDir(blockDir); err == nil {
		for _, e := range entries {
			name := e
			dir := filepath.Join(blockDir, name)
			info, ok := disks[name]
			if !ok {
				info = map[string]any{"name": name}
				disks[name] = info
			}
			if sz := parseUint(s.readTrim(filepath.Join(dir, "size"))); sz > 0 {
				info["size_bytes"] = sz * 512
			}
			info["rotational"] = s.readTrim(filepath.Join(dir, "queue", "rotational")) == "1"
			if rem := s.readTrim(filepath.Join(dir, "removable")); rem != "" {
				info["removable"] = rem == "1"
			}
			if model := s.readTrim(filepath.Join(dir, "device", "model")); model != "" {
				info["model"] = model
			}
			if vendor := s.readTrim(filepath.Join(dir, "device", "vendor")); vendor != "" {
				info["vendor"] = vendor
			}
			if state := s.readTrim(filepath.Join(dir, "device", "state")); state != "" {
				info["state"] = state
			}
			if lba := s.readTrim(filepath.Join(dir, "queue", "logical_block_size")); lba != "" {
				info["logical_block_size"] = parseUint(lba)
			}
			info["dev_path"] = filepath.Join("/dev", name)
		}
	}

	// diskstats
	diskStats := map[string]map[string]any{}
	if ds := s.readTrim(filepath.Join(s.BaseProc, "diskstats")); ds != "" {
		for _, line := range strings.Split(ds, "\n") {
			fields := strings.Fields(line)
			if len(fields) < 14 {
				continue
			}
			name := fields[2]
			diskStats[name] = map[string]any{
				"reads_completed":  parseUint(fields[3]),
				"reads_merged":     parseUint(fields[4]),
				"sectors_read":     parseUint(fields[5]),
				"ms_reading":       parseUint(fields[6]),
				"writes_completed": parseUint(fields[7]),
				"writes_merged":    parseUint(fields[8]),
				"sectors_written":  parseUint(fields[9]),
				"ms_writing":       parseUint(fields[10]),
				"io_in_progress":   parseUint(fields[11]),
				"ms_doing_io":      parseUint(fields[12]),
				"weighted_ms_io":   parseUint(fields[13]),
			}
		}
	}

	result := make([]map[string]any, 0, len(disks))
	for name, v := range disks {
		if st, ok := diskStats[name]; ok {
			v["diskstats"] = st
		}
		result = append(result, v)
	}
	return map[string]any{"disks": result, "count": len(result)}, nil
}

// DiskUsage only stats known local mount points. Never resolve a client path.
func (s *Service) DiskUsage(ctx context.Context, args map[string]any) (any, error) {
	requested := getString(args, "mount")
	mounts := strings.Split(s.readTrim(filepath.Join(s.BaseProc, "mounts")), "\n")
	rows := []map[string]any{}
	seen := map[string]bool{}
	for _, line := range mounts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		mount := fields[1]
		if requested != "" && requested != mount || seen[mount] {
			continue
		}
		switch mount {
		case "/", "/var", "/home", "/boot", "/srv", "/opt", "/var/lib":
		default:
			continue
		}
		switch fields[2] {
		case "ext2", "ext3", "ext4", "xfs", "btrfs", "zfs", "overlay", "f2fs", "bcachefs":
		default:
			continue
		}
		seen[mount] = true
		var stat unix.Statfs_t
		if err := unix.Statfs(mount, &stat); err != nil {
			if requested != "" {
				return nil, err
			}
			continue
		}
		block := uint64(stat.Bsize)
		rows = append(rows, map[string]any{
			"mount":  mount,
			"fstype": fields[2],
			"inodes": uint64(stat.Files), "free_inodes": uint64(stat.Ffree),
			"total_bytes":     stat.Blocks * block,
			"available_bytes": stat.Bavail * block,
			"used_bytes":      (stat.Blocks - stat.Bfree) * block,
		})
	}
	if requested != "" && len(rows) == 0 {
		return nil, fmt.Errorf("mount unavailable or not allowed")
	}
	return map[string]any{"filesystems": rows}, nil
}
