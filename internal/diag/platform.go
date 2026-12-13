package diag

import (
	"context"
	"time"

	"github.com/ASlava12/diagnosis/internal/snapshot"
)

func (s *Service) status(path string) snapshot.Status {
	var v snapshot.Status
	if s.FS == nil {
		return v
	}
	b, err := s.FS.ReadFileLimited(path, snapshot.MaxBytes+1)
	if err != nil {
		return v
	}
	v, _ = snapshot.DecodeStatus(b, path, time.Now())
	return v
}

func (s *Service) platformTools() map[string]handler {
	out := map[string]handler{}
	st := s.status(snapshot.StatusFile)
	if len(st.Volumes) > 0 && s.installed(snapshot.LVM) {
		for i := range st.Volumes {
			v := &st.Volumes[i]
			v.Name = safeLabel(v.Name)
			v.Group = safeLabel(v.Group)
		}
		out["get_lvm_status"] = simple(func(context.Context) (any, error) { return result{"volumes": st.Volumes, "collected_at": st.Time}, nil })
	}
	if len(st.Vdevs) > 0 && s.installed(snapshot.Zpool) {
		for i := range st.Vdevs {
			st.Vdevs[i].Pool = safeLabel(st.Vdevs[i].Pool)
		}
		out["get_zfs_health"] = simple(func(context.Context) (any, error) { return result{"vdevs": st.Vdevs, "collected_at": st.Time}, nil })
	}
	for name, rows := range st.Readings {
		path, ok := snapshot.Utility[name]
		if !ok || len(rows) == 0 || !s.installed(path) {
			continue
		}
		out[name] = simple(func(context.Context) (any, error) {
			return result{"readings": rows, "collected_at": st.Time, "age_seconds": int(time.Since(st.Time).Seconds())}, nil
		})
	}
	if fn := out["get_clock_sync"]; fn != nil {
		out["get_time_drift"] = fn
	}
	if len(st.Units) > 0 {
		for i := range st.Units {
			st.Units[i].Name = safeLabel(st.Units[i].Name)
		}
		var names []string
		switch st.Manager {
		case "", "systemd":
			if s.installed(snapshot.Systemctl) {
				names = []string{"list_failed_services", "get_service_status", "get_service_resources", "get_service_restarts"}
			}
		case "upstart":
			if s.installed(snapshot.Initctl) {
				names = []string{"get_service_status"}
			}
		case "openrc", "sysv":
			names = []string{"get_service_status"}
		}
		for _, name := range names {
			out[name] = func(ctx context.Context, args result) (any, error) {
				items := []snapshot.Unit{}
				filter := getString(args, "name")
				for _, u := range st.Units {
					if filter != "" && u.Name != filter || name == "list_failed_services" && u.State != "failed" || name == "get_service_restarts" && u.Restarts == 0 {
						continue
					}
					items = append(items, u)
				}
				return result{"manager": st.Manager, "services": items, "count": len(items), "collected_at": st.Time}, nil
			}
		}
	}
	if s.LinuxOnly {
		return out
	}
	containers := s.status(snapshot.DockerFile)
	for i := range containers.Containers {
		containers.Containers[i].Name = safeLabel(containers.Containers[i].Name)
	}
	if len(containers.Containers) > 0 {
		out["list_containers"] = simple(func(ctx context.Context) (any, error) {
			return result{"containers": containers.Containers, "truncated": containers.Truncated, "collected_at": containers.Time}, nil
		})
	}
	groups := s.cachedGroups()
	if len(groups.Rows) > 0 {
		out["get_container_resources"] = simple(func(context.Context) (any, error) {
			return result{"containers": groups.Rows, "truncated": groups.Truncated}, nil
		})
		if groups.pidCount > 0 {
			out["get_container_processes"] = func(ctx context.Context, args result) (any, error) {
				pid := getInt(args, "pid", -1)
				rows := []result{}
				for _, g := range groups.Rows {
					pids, _ := g["pids"].([]int)
					for _, n := range pids {
						if pid == -1 || pid == n {
							rows = append(rows, result{"pid": n, "id": g["id"], "runtime": g["runtime"]})
						}
					}
				}
				return result{"processes": rows, "truncated": groups.Truncated}, ctx.Err()
			}
		}
	}
	if len(containers.Containers) > 0 || len(groups.Rows) > 0 {
		health := s.containerHealth(containers, groups)
		out["get_container_health"] = simple(func(context.Context) (any, error) { return health, nil })
	}
	return out
}

func (s *Service) cachedHealth(record func(string, int, string), include func(string) bool) {
	if include("smart") {
		if fn := s.optionalTools()["get_disk_smart"]; fn != nil {
			raw, _ := fn(context.Background(), nil)
			if d, ok := raw.(diskReport); ok {
				for _, disk := range d.Disks {
					level := map[string]int{"failed": 3, "warning": 2, "passed": 1}[disk.Health]
					record("smart "+disk.Device, level, disk.Health)
				}
			}
		}
	}
	if include("systemd") {
		if st := s.status(snapshot.StatusFile); len(st.Units) > 0 && (st.Manager == "" || st.Manager == "systemd") && s.installed(snapshot.Systemctl) {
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
	}
	if s.LinuxOnly || !include("docker") {
		return
	}
	st := s.status(snapshot.DockerFile)
	groups := s.cachedGroups()
	if len(st.Containers) > 0 || len(groups.Rows) > 0 {
		summary := s.containerHealth(st, groups)
		if summary["problem_count"].(int) > 0 {
			record("docker", 2, "unhealthy, dead, restarting or OOM-killed containers")
		} else if len(st.Containers) > 0 && !st.Truncated {
			record("docker", 1, "")
		}
	}
}
