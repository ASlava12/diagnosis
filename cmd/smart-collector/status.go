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

func status() error {
	s := snapshot.Status{Time: time.Now().UTC()}
	if b, code := run(snapshot.Systemctl, "show", "--no-pager", "--property=Id,ActiveState,NRestarts,MemoryCurrent,CPUUsageNSec,TasksCurrent", "*.service"); code == 0 {
		s.Units = units(b)
	}
	fmt.Fprintf(os.Stderr, "collected %d service records\n", len(s.Units))
	s.Readings = extras(run)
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
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() || !snapshot.ContainerID.MatchString(id) {
			continue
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
		if len(s.Containers) >= 512 {
			break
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
	return atomicWrite(path, data, 0640)
}
