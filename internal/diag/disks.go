package diag

import (
	"bufio"
	"context"
	"fmt"
	"path/filepath"
	"strings"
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

// DiskUsage returns df output for a mount point (or all), parsed.
func (s *Service) DiskUsage(ctx context.Context, rawArgs map[string]any) (any, error) {
	if s.Runner == nil {
		return nil, fmt.Errorf("command runner is not configured")
	}
	args := normalizeArgs(rawArgs)
	mount := getString(args, "mount")
	cmdArgs := []string{"-P"}
	if mount != "" {
		mount = filepath.Clean(mount)
		if !strings.HasPrefix(mount, "/") || strings.ContainsAny(mount, ";|&$`)\\") {
			return nil, fmt.Errorf("invalid mount path %q", mount)
		}
		cmdArgs = append(cmdArgs, mount)
	}
	out, err := s.Runner.run(ctx, "df", cmdArgs...)
	if err != nil {
		return nil, err
	}
	return parseDf(string(truncateBytes(out.stdout, s.Limits.MaxOutputBytes))), nil
}

func parseDf(out string) map[string]any {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 2 {
		return map[string]any{"filesystems": []any{}}
	}
	header := strings.Fields(lines[0])
	var fsList []map[string]any
	for _, line := range lines[1:] {
		fields := strings.Fields(line)
		if len(fields) < len(header) {
			continue
		}
		row := map[string]any{}
		for i, h := range header {
			if i < len(fields) {
				row[normalizeDfHeader(h)] = fields[i]
			}
		}
		fsList = append(fsList, row)
	}
	return map[string]any{"filesystems": fsList}
}

func normalizeDfHeader(h string) string {
	h = strings.ToLower(strings.ReplaceAll(h, "%", "_pct"))
	h = strings.ReplaceAll(h, " ", "_")
	return h
}
