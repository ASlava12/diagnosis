package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ASlava12/diagnosis/internal/snapshot"
)

func number(v string) *uint64 {
	n, err := strconv.ParseUint(v, 10, 64)
	if err != nil {
		return nil
	}
	return &n
}

func units(data []byte) []snapshot.Unit {
	var out []snapshot.Unit
	for _, block := range strings.Split(strings.TrimSpace(string(data)), "\n\n") {
		var u snapshot.Unit
		for _, line := range strings.Split(block, "\n") {
			k, v, _ := strings.Cut(line, "=")
			switch k {
			case "Id":
				u.Name = v
			case "ActiveState":
				u.State = v
			case "MemoryCurrent":
				u.Memory = number(v)
			case "TasksCurrent":
				u.Tasks = number(v)
			case "CPUUsageNSec":
				u.CPU = number(v)
			case "NRestarts":
				if n := number(v); n != nil {
					u.Restarts = *n
				}
			}
		}
		if snapshot.Label.MatchString(u.Name) && strings.HasSuffix(u.Name, ".service") && snapshot.Label.MatchString(u.State) {
			out = append(out, u)
		}
		if len(out) == 1024 {
			break
		}
	}
	return out
}

func status(upstart []byte) error {
	s := snapshot.Status{Time: time.Now().UTC()}
	if upstart != nil {
		s.Manager = "upstart"
		s.Units = upstartUnits(upstart)
	} else if st, err := os.Stat("/run/openrc/softlevel"); err == nil && st.Mode().IsRegular() {
		s.Manager = "openrc"
		s.Units = openRCUnits("/run/openrc")
	} else if b, code := run(snapshot.Systemctl, "show", "--no-pager", "--property=Id,ActiveState,NRestarts,MemoryCurrent,CPUUsageNSec,TasksCurrent", "*.service"); code == 0 {
		s.Manager = "systemd"
		s.Units = units(b)
	} else if b, code := run(snapshot.Initctl, "list"); code == 0 && len(b) > 0 {
		s.Manager = "upstart"
		s.Units = upstartUnits(b)
	} else if pid, _ := os.ReadFile("/proc/1/comm"); strings.TrimSpace(string(pid)) == "init" {
		s.Manager = "sysv"
		s.Units = sysvUnits("/etc")
	}
	fmt.Fprintf(os.Stderr, "collected %d service records\n", len(s.Units))
	s.Readings = extras(run)
	storageStatus(&s, run)
	return saveStatus(snapshot.StatusFile, s)
}

// No Docker API socket. Decode only state fields from local Docker metadata.
// Environment, mounts, command arguments, labels and health logs are omitted.
func dockerState(id string, r io.Reader) (snapshot.Container, error) {
	var data struct {
		Name         string
		RestartCount int
		State        struct {
			Running, Paused, Restarting, OOMKilled, Dead bool
			Health                                       struct{ Status string }
		}
	}
	if err := json.NewDecoder(io.LimitReader(r, 2<<20)).Decode(&data); err != nil {
		return snapshot.Container{}, err
	}
	state := data.State
	d := snapshot.Container{ID: id, Restarts: data.RestartCount, OOM: state.OOMKilled, State: "stopped"}
	name := strings.TrimPrefix(data.Name, "/")
	if snapshot.Label.MatchString(name) {
		d.Name = name
	}
	switch {
	case state.Dead:
		d.State = "dead"
	case state.Restarting:
		d.State = "restarting"
	case state.Paused:
		d.State = "paused"
	case state.Running:
		d.State = "running"
	}
	switch state.Health.Status {
	case "healthy", "unhealthy", "starting":
		d.Health = state.Health.Status
	}
	return d, nil
}

func dockerStatus() error {
	const root = "/var/lib/docker/containers"
	s := snapshot.Status{Time: time.Now().UTC()}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer dir.Close()
	folder, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer folder.Close()
	entries, err := folder.ReadDir(2049)
	if err == io.EOF {
		err = nil
	}
	if len(entries) > 2048 {
		entries = entries[:2048]
		s.Truncated = true
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() || !snapshot.ContainerID.MatchString(id) {
			continue
		}
		if len(s.Containers) >= 512 {
			s.Truncated = true
			break
		}
		f, err := dir.Open(filepath.Join(id, "config.v2.json"))
		if err != nil {
			continue
		}
		d, err := dockerState(id, f)
		f.Close()
		if err == nil {
			s.Containers = append(s.Containers, d)
		}
	}
	return saveStatus(snapshot.DockerFile, s)
}

func saveStatus(path string, s snapshot.Status) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if len(data) > snapshot.MaxBytes {
		return fmt.Errorf("status snapshot too large")
	}
	if _, err := snapshot.DecodeStatus(data, path, time.Now()); err != nil {
		return err
	}
	return atomicWrite(path, data, 0640)
}

func upstartUnits(data []byte) []snapshot.Unit {
	var out []snapshot.Unit
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || !snapshot.Label.MatchString(f[0]) {
			continue
		}
		state, _, _ := strings.Cut(f[1], ",")
		switch state {
		case "start/running":
			state = "active"
		case "stop/waiting":
			state = "inactive"
		case "start/starting", "start/pre-start", "start/post-start":
			state = "activating"
		case "stop/stopping", "stop/pre-stop", "stop/post-stop":
			state = "deactivating"
		default:
			continue
		}
		out = append(out, snapshot.Unit{Name: f[0], State: state})
		if len(out) == 1024 {
			break
		}
	}
	return out
}

// Report configured runlevels only. Executing a service's status action
// would run arbitrary administrator-provided shell code.
func sysvUnits(etc string) []snapshot.Unit {
	entries, _ := os.ReadDir(filepath.Join(etc, "init.d"))
	var out []snapshot.Unit
	for _, e := range entries {
		if e.IsDir() || !snapshot.Label.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
			continue
		}
		unit := snapshot.Unit{Name: e.Name(), State: "unknown"}
		for _, level := range []string{"2", "3", "4", "5"} {
			paths, _ := filepath.Glob(filepath.Join(etc, "rc"+level+".d", "S[0-9][0-9]"+e.Name()))
			for _, p := range paths {
				if target, err := os.Readlink(p); err == nil && filepath.Base(target) == e.Name() {
					unit.Runlevels = append(unit.Runlevels, level)
					break
				}
			}
		}
		out = append(out, unit)
		if len(out) == 1024 {
			break
		}
	}
	return out
}

// OpenRC keeps runtime markers in root-managed directories. Read names only.
// A started marker records OpenRC state, not a process liveness guarantee.
func openRCUnits(root string) []snapshot.Unit {
	var out []snapshot.Unit
	seen := map[string]bool{}
	for _, group := range []struct{ dir, state string }{
		{"failed", "failed"}, {"stopping", "deactivating"}, {"starting", "activating"}, {"started", "active"},
	} {
		dir, err := os.Open(filepath.Join(root, group.dir))
		if err != nil {
			continue
		}
		entries, _ := dir.ReadDir(1024)
		dir.Close()
		for _, e := range entries {
			name := e.Name()
			if e.Type()&os.ModeSymlink == 0 || !snapshot.Label.MatchString(name) || seen[name] {
				continue
			}
			seen[name] = true
			out = append(out, snapshot.Unit{Name: name, State: group.state})
			if len(out) == 1024 {
				return out
			}
		}
	}
	return out
}
