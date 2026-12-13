package diag

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"github.com/ASlava12/diagnosis/internal/snapshot"
)

func (s *Service) status(path string) snapshot.Status {
	var v snapshot.Status
	if s.FS == nil {
		return v
	}
	b, err := s.FS.ReadFileLimited(path, snapshot.MaxBytes+1)
	if err != nil || len(b) > snapshot.MaxBytes || json.Unmarshal(b, &v) != nil || v.Time.After(time.Now()) || time.Since(v.Time) > 5*time.Minute {
		return snapshot.Status{}
	}
	return v
}

func (s *Service) platformTools() map[string]handler {
	out := map[string]handler{}
	st := s.status(snapshot.StatusFile)
	for name, rows := range st.Readings {
		path, ok := snapshot.Utility[name]
		if !ok || len(rows) == 0 || !s.installed(path) {
			continue
		}
		out[name] = simple(func(context.Context) (any, error) {
			return result{"readings": rows, "collected_at": st.Time, "age_seconds": int(time.Since(st.Time).Seconds())}, nil
		})
	}
	if len(st.Units) > 0 && s.installed(snapshot.Systemctl) {
		for _, name := range []string{"list_failed_services", "get_service_status", "get_service_resources", "get_service_restarts"} {
			out[name] = func(ctx context.Context, args result) (any, error) {
				items := []snapshot.Unit{}
				filter := getString(args, "name")
				for _, u := range st.Units {
					if filter != "" && u.Name != filter || name == "list_failed_services" && u.State != "failed" || name == "get_service_restarts" && u.Restarts == 0 {
						continue
					}
					items = append(items, u)
				}
				return result{"services": items, "count": len(items), "collected_at": st.Time}, nil
			}
		}
	}
	containers := s.status(snapshot.DockerFile)
	if len(containers.Containers) > 0 {
		out["list_containers"] = simple(func(ctx context.Context) (any, error) {
			return result{"containers": containers.Containers, "collected_at": containers.Time}, nil
		})
	}
	if s.FS != nil {
		if rows := s.dockerGroups(); len(rows) > 0 {
			out["get_container_resources"] = simple(func(context.Context) (any, error) { return result{"containers": rows}, nil })
		}
	}
	return out
}

// Only the kernel's canonical Docker cgroup names are accepted.
func (s *Service) dockerGroups() []result {
	var out []result
	for _, parent := range []string{"fs/cgroup/system.slice", "fs/cgroup/docker"} {
		entries, _ := s.FS.ReadDir(filepath.Join(s.BaseSys, parent))
		for _, name := range entries {
			id := name
			if parent == "fs/cgroup/system.slice" {
				if !strings.HasPrefix(name, "docker-") || !strings.HasSuffix(name, ".scope") {
					continue
				}
				id = strings.TrimSuffix(strings.TrimPrefix(name, "docker-"), ".scope")
			}
			if !snapshot.ContainerID.MatchString(id) {
				continue
			}
			base := parent + "/" + name + "/"
			row := result{"id": id}
			for _, key := range []string{"memory.current", "memory.max", "pids.current", "pids.max", "cpu.max"} {
				if v := s.sys(base + key); v != "" {
					row[key] = v
				}
			}
			for _, file := range []string{"cpu.stat", "memory.events"} {
				for _, line := range strings.Split(s.sys(base+file), "\n") {
					f := strings.Fields(line)
					if len(f) != 2 {
						continue
					}
					switch f[0] {
					case "usage_usec", "throttled_usec", "oom", "oom_kill":
						row[f[0]] = parseUint(f[1])
					}
				}
			}
			if len(row) > 1 {
				out = append(out, row)
			}
			if len(out) == 256 {
				return out
			}
		}
	}
	return out
}

func (s *Service) cachedHealth(record func(string, int, string)) {
	if fn := s.optionalTools()["get_disk_smart"]; fn != nil {
		raw, _ := fn(context.Background(), nil)
		b, _ := json.Marshal(raw)
		var d struct{ Disks []snapshot.Disk }
		if json.Unmarshal(b, &d) == nil {
			for _, disk := range d.Disks {
				level := map[string]int{"failed": 3, "warning": 2, "passed": 1}[disk.Health]
				record("smart "+disk.Device, level, disk.Health)
			}
		}
	}
	if st := s.status(snapshot.StatusFile); len(st.Units) > 0 && s.installed(snapshot.Systemctl) {
		failed := false
		for _, u := range st.Units {
			if u.State == "failed" {
				failed = true
			}
		}
		if failed {
			record("systemd", 2, "failed units present")
		} else {
			record("systemd", 1, "")
		}
	}
	if st := s.status(snapshot.DockerFile); len(st.Containers) > 0 {
		level := 1
		for _, d := range st.Containers {
			if d.OOM || d.Health == "unhealthy" || d.State == "restarting" || d.State == "dead" {
				level = 2
			}
		}
		record("docker", level, "unhealthy, dead, restarting or OOM-killed containers")
	}
}
