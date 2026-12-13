// Command smart-collector runs from a local systemd timer. It has no listener
// and accepts device names exclusively from the administrator's unit.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/ASlava12/diagnosis/internal/snapshot"
)

type output struct{ data bytes.Buffer }

func (o *output) Write(p []byte) (int, error) {
	if len(p)+o.data.Len() > 1<<20 {
		return 0, errors.New("output limit")
	}
	return o.data.Write(p)
}

type command func(string, ...string) ([]byte, int)

func run(path string, args ...string) ([]byte, int) {
	file := snapshot.OpenVerified(path)
	if file == nil {
		return nil, -1
	}
	defer file.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Path = "/proc/self/fd/3"
	cmd.ExtraFiles = []*os.File{file}
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/sbin:/usr/bin"}
	cmd.WaitDelay = time.Second
	var buf output
	cmd.Stdout = &buf
	if path == snapshot.Systemctl {
		cmd.Stderr = os.Stderr
	}
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, -1
	}
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return nil, -1
		}
	}
	return buf.data.Bytes(), cmd.ProcessState.ExitCode()
}

func collectDisk(dev string, invoke command) snapshot.Disk {
	isNVMe := strings.HasPrefix(dev, "/dev/nvme")
	args := []string{"-j", "-H", "-A"}
	if !isNVMe {
		args = append(args, "-n", "standby,3")
	}
	data, status := invoke(snapshot.Smartctl, append(args, dev)...)
	if !isNVMe && status == 3 {
		return snapshot.Disk{Device: dev, Source: "smartctl", Health: "standby"}
	}
	// smartctl reports drive failures in its exit bitmask. Keep the
	// health data even when the drive reports a problem.
	if status >= 0 && status&3 == 0 {
		if d, ok := parseSMART(data, dev); ok {
			if status&8 != 0 {
				d.Health = "failed"
			}
			return d
		}
	}
	if isNVMe {
		data, status = invoke(snapshot.NVMe, "smart-log", "--output-format=json", dev)
		if status == 0 {
			if d, ok := parseNVMe(data, dev); ok {
				return d
			}
		}
	}
	return snapshot.Disk{Device: dev, Health: "unavailable"}
}

func publish(path string, s snapshot.Snapshot) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if _, err := snapshot.Decode(data, time.Now()); err != nil {
		return err
	}
	return atomicWrite(path, data, 0644)
}
func atomicWrite(path string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".smart-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Chmod(mode)
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

func collect(devices []string) error {
	if len(devices) > snapshot.MaxDevices {
		return errors.New("too many devices")
	}
	seen := map[string]bool{}
	for _, dev := range devices {
		if !snapshot.ValidDevice(dev) || seen[dev] {
			return errors.New("invalid or duplicate device")
		}
		seen[dev] = true
	}
	s := snapshot.Snapshot{Version: 1, CollectedAt: time.Now().UTC(), Disks: []snapshot.Disk{}, Sensors: []snapshot.Sensor{}}
	for _, dev := range devices {
		d := snapshot.Disk{Device: dev, Health: "unavailable"}
		if info, err := os.Lstat(dev); err == nil && info.Mode()&os.ModeType == os.ModeDevice {
			d = collectDisk(dev, run)
		}
		s.Disks = append(s.Disks, d)
		log.Printf("device=%s source=%s state=%s", dev, d.Source, d.Health)
	}
	if err := dropCapabilities(); err != nil {
		return fmt.Errorf("drop privileges: %w", err)
	}
	if b, status := run(snapshot.Sensors, "-j"); status == 0 {
		s.Sensors = parseSensors(b)
	}
	s.Metrics = collectMetrics(run)
	log.Printf("sensor channels=%d disk_io=%d cpu_usage=%d vm=%t numa=%d topology=%d geometry=%d", len(s.Sensors), len(s.DiskIO), len(s.CPUs), s.VM != nil, len(s.NUMA), len(s.Topology), len(s.Geometry))
	if err := publish(snapshot.File, s); err != nil {
		return fmt.Errorf("publish snapshot: %w", err)
	}
	return nil
}

func main() {
	var err error
	switch {
	case len(os.Args) == 2 && os.Args[1] == "--print-utility-hashes":
		err = snapshot.PrintManifest(os.Stdout)
	case len(os.Args) == 2 && os.Args[1] == "--list-upstart":
		data, code := run(snapshot.Initctl, "list")
		if code != 0 {
			err = snapshot.ErrInvalid
		} else {
			_, err = os.Stdout.Write(data)
		}
	case len(os.Args) == 2 && os.Args[1] == "--status":
		err = status(nil)
	case len(os.Args) == 2 && os.Args[1] == "--upstart":
		var data []byte
		data, err = io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
		if err == nil {
			err = status(data)
		}
	case len(os.Args) == 2 && os.Args[1] == "--docker":
		err = dockerStatus()
	default:
		err = collect(os.Args[1:])
	}
	if err != nil {
		log.Fatal(err)
	}
}
