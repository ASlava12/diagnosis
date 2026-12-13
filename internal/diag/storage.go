package diag

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/ASlava12/diagnosis/internal/snapshot"
)

var mapperName = regexp.MustCompile(`^dm-[0-9]+$`)
var btrfsID = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

func (s *Service) multipath() result {
	names, more, _ := s.FS.readNames(filepath.Join(s.BaseSys, "block"), 1024)
	var maps []result
	for _, name := range names {
		if !mapperName.MatchString(name) {
			continue
		}
		base := "block/" + name + "/"
		if !strings.HasPrefix(s.sys(base+"dm/uuid"), "mpath-") {
			continue
		}
		members, truncated, err := s.FS.readNames(filepath.Join(s.BaseSys, base, "slaves"), 64)
		if err != nil {
			continue
		}
		more = more || truncated
		var paths []result
		for _, dev := range members {
			if !snapshot.BlockName(dev) {
				continue
			}
			state := strings.TrimSpace(s.sys("block/" + dev + "/device/state"))
			switch state {
			case "running", "offline", "blocked", "quiesce", "transport-offline", "deleted", "cancel", "created", "created-blocked":
				paths = append(paths, result{"device": dev, "scsi_state": state})
			}
		}
		if len(paths) > 0 {
			maps = append(maps, result{"device": name, "paths": paths})
		}
		if len(maps) == 64 {
			more = true
			break
		}
	}
	if len(maps) == 0 {
		return nil
	}
	return result{"maps": maps, "truncated": more}
}

func (s *Service) btrfs() result {
	names, more, _ := s.FS.readNames(filepath.Join(s.BaseSys, "fs/btrfs"), 128)
	var rows []result
	for _, uuid := range names {
		if !btrfsID.MatchString(uuid) {
			continue
		}
		base := "fs/btrfs/" + uuid + "/"
		data := result{}
		for _, kind := range []string{"data", "metadata", "system"} {
			dir := base + "allocation/" + kind + "/"
			total, e1 := strconv.ParseUint(strings.TrimSpace(s.sys(dir+"total_bytes")), 10, 64)
			used, e2 := strconv.ParseUint(strings.TrimSpace(s.sys(dir+"bytes_used")), 10, 64)
			if e1 == nil && e2 == nil && total > 0 && used <= total {
				data[kind] = result{"allocated_bytes": total, "used_bytes": used, "used_percent": pct(used, total)}
			}
		}
		devs, truncated, _ := s.FS.readNames(filepath.Join(s.BaseSys, base, "devinfo"), 64)
		more = more || truncated
		var devices []result
		for _, id := range devs {
			n, e := strconv.ParseUint(id, 10, 64)
			if e != nil {
				continue
			}
			stats := numbers(s.sys(base+"devinfo/"+id+"/error_stats"), map[string]string{
				"write_errs": "write_errors", "read_errs": "read_errors", "flush_errs": "flush_errors", "corruption_errs": "corruption_errors", "generation_errs": "generation_errors"})
			if len(stats) > 0 {
				stats["device_id"] = n
				devices = append(devices, stats)
			}
		}
		if len(devices) > 0 {
			data["devices"] = devices
		}
		if len(data) > 0 {
			data["index"] = len(rows)
			rows = append(rows, data)
		}
		if len(rows) >= 32 {
			more = true
			break
		}
	}
	if len(rows) == 0 {
		return nil
	}
	return result{"filesystems": rows, "truncated": more}
}
