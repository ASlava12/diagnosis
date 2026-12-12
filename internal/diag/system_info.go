package diag

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// SystemInfo returns basic kernel, OS and host identity facts.
func (s *Service) SystemInfo(ctx context.Context) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := map[string]any{
		"goos":            runtime.GOOS,
		"goarch":          runtime.GOARCH,
		"kernel":          s.readTrim(filepath.Join(s.BaseProc, "sys", "kernel", "osrelease")),
		"kernel_version":  s.readTrim(filepath.Join(s.BaseProc, "sys", "kernel", "version")),
		"hostname":        firstNonEmptyString(s.readTrim(filepath.Join(s.BaseProc, "sys", "kernel", "hostname")), s.readTrim(filepath.Join(s.BaseEtc, "hostname"))),
		"os_release_raw":  truncateString(s.readTrim(filepath.Join(s.BaseEtc, "os-release")), 4096),
		"product_name":    s.readTrim(filepath.Join(s.BaseSys, "devices", "virtual", "dmi", "id", "product_name")),
		"sys_vendor":      s.readTrim(filepath.Join(s.BaseSys, "devices", "virtual", "dmi", "id", "sys_vendor")),
		"board_name":      s.readTrim(filepath.Join(s.BaseSys, "devices", "virtual", "dmi", "id", "board_name")),
		"bios_version":    s.readTrim(filepath.Join(s.BaseSys, "devices", "virtual", "dmi", "id", "bios_version")),
		"boot_id":         s.readTrim(filepath.Join(s.BaseProc, "sys", "kernel", "random", "boot_id")),
		"selinux_enforce": s.readTrim(filepath.Join(s.BaseSys, "fs", "selinux", "enforce")),
	}
	for k, v := range parseOSRelease(stringAny(out["os_release_raw"])) {
		out["os_"+k] = v
	}
	return compactMap(out), nil
}

// CPUInfo returns parsed /proc/cpuinfo summaries.
func (s *Service) CPUInfo(ctx context.Context) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	raw := s.readTrim(filepath.Join(s.BaseProc, "cpuinfo"))
	sections := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n\n")
	var processors int
	models := map[string]struct{}{}
	vendors := map[string]struct{}{}
	flags := map[string]struct{}{}
	cpuSpeed := map[string]struct{}{}
	physicalIDs := map[string]struct{}{}
	for _, sec := range sections {
		kv := map[string]string{}
		for _, line := range strings.Split(sec, "\n") {
			k, v, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			kv[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
		if _, ok := kv["processor"]; ok {
			processors++
		}
		if m := firstNonEmptyString(kv["model name"], kv["Model name"], kv["uapi_name"]); m != "" {
			models[m] = struct{}{}
		}
		if v := kv["vendor_id"]; v != "" {
			vendors[v] = struct{}{}
		}
		if v := firstNonEmptyString(kv["cpu MHz"], kv["Clock"]); v != "" {
			cpuSpeed[v] = struct{}{}
		}
		if id := firstNonEmptyString(kv["physical id"], kv["core id"], kv["socket"]); id != "" {
			physicalIDs[id] = struct{}{}
		}
		if f := kv["flags"]; f != "" {
			for _, flag := range strings.Fields(f) {
				if len(flags) < 300 {
					flags[flag] = struct{}{}
				}
			}
		}
	}
	out := map[string]any{
		"logical_processors": processors,
		"model_names":        sortedKeys(models, s.Limits.MaxResultItems),
		"vendor_ids":         sortedKeys(vendors, s.Limits.MaxResultItems),
		"cpu_speed_mhz":      sortedKeys(cpuSpeed, 20),
		"physical_ids":       sortedKeys(physicalIDs, s.Limits.MaxResultItems),
		"flags_sample":       sortedKeys(flags, 120),
		"raw_present":        raw != "",
	}
	return compactMap(out), nil
}

// Filesystems returns /proc/mounts and /proc/filesystems summaries.
func (s *Service) Filesystems(ctx context.Context) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	mounts := []map[string]any{}
	for _, line := range strings.Split(s.readTrim(filepath.Join(s.BaseProc, "mounts")), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		mounts = append(mounts, map[string]any{
			"device":  fields[0],
			"mount":   fields[1],
			"fstype":  fields[2],
			"options": fields[3],
			"dump":    optionalField(fields, 4),
			"fsck":    optionalField(fields, 5),
		})
	}
	supported := []map[string]any{}
	for _, line := range strings.Split(s.readTrim(filepath.Join(s.BaseProc, "filesystems")), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line == "nodev   sysfs" {
			// still include most; the filter above was just example; include all non-empty
		}
		if line == "" {
			continue
		}
		nodev := strings.HasPrefix(line, "nodev")
		name := strings.TrimSpace(strings.TrimPrefix(line, "nodev"))
		supported = append(supported, map[string]any{
			"name":  name,
			"nodev": nodev,
		})
	}
	if len(mounts) > s.Limits.MaxResultItems {
		mounts = mounts[:s.Limits.MaxResultItems]
	}
	if len(supported) > s.Limits.MaxResultItems {
		supported = supported[:s.Limits.MaxResultItems]
	}
	return map[string]any{
		"mounts":      mounts,
		"mount_count": len(mounts),
		"filesystems": supported,
		"fs_count":    len(supported),
	}, nil
}

// DNS reads resolver configuration from /etc/resolv.conf and hostname files.
func (s *Service) DNS(ctx context.Context) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	resolv := s.readTrim(filepath.Join(s.BaseEtc, "resolv.conf"))
	var nameservers, search, options []string
	for _, line := range strings.Split(resolv, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		switch strings.ToLower(fields[0]) {
		case "nameserver":
			if len(fields) > 1 {
				nameservers = append(nameservers, fields[1])
			}
		case "search", "domain":
			if len(fields) > 1 {
				search = append(search, fields[1:]...)
			}
		case "options":
			if len(fields) > 1 {
				options = append(options, fields[1:]...)
			}
		}
	}
	out := map[string]any{
		"hostname":       firstNonEmptyString(s.readTrim(filepath.Join(s.BaseProc, "sys", "kernel", "hostname")), s.readTrim(filepath.Join(s.BaseEtc, "hostname"))),
		"nameservers":    limitStrings(nameservers, s.Limits.MaxResultItems),
		"search":         limitStrings(search, s.Limits.MaxResultItems),
		"options":        limitStrings(options, s.Limits.MaxResultItems),
		"resolv_present": resolv != "",
		"resolv_text":    truncateString(resolv, 4096),
	}
	return compactMap(out), nil
}

func parseOSRelease(text string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.Trim(strings.TrimSpace(v), "\"'")
		if k != "" {
			out[k] = v
		}
	}
	return out
}

func firstNonEmptyString(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func optionalField(fields []string, idx int) string {
	if idx < len(fields) {
		return fields[idx]
	}
	return ""
}

func sortedKeys(m map[string]struct{}, limit int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if limit > 0 && len(keys) > limit {
		keys = append(keys[:limit], fmt.Sprintf("...(%d more)", len(keys)-limit))
	}
	return keys
}

func limitStrings(in []string, limit int) []string {
	if limit <= 0 || len(in) <= limit {
		return in
	}
	out := append([]string{}, in[:limit]...)
	return append(out, fmt.Sprintf("...(%d more)", len(in)-limit))
}
