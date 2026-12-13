package diag

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/ASlava12/diagnosis/internal/snapshot"
)

type sampleInfo struct {
	Available   bool       `json:"available"`
	CollectedAt *time.Time `json:"collected_at,omitempty"`
	Age         int64      `json:"age_seconds"`
	Stale       bool       `json:"stale"`
}

// A fresh successful sample and the executable that produced it must both
// exist. The agent checks ownership and pins without executing the utility.
func (s *Service) installed(path string) bool {
	if s.UtilityRoot == "" {
		return false
	}
	if s.UtilityRoot == "/" {
		return snapshot.TrustedExecutable(path)
	}
	info, err := os.Stat(filepath.Join(s.UtilityRoot, path))
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0
}

// Capture one validated snapshot for a dispatch. No utility path or command
// is derived from request arguments, snapshot strings or PATH.
func (s *Service) optionalTools() map[string]handler {
	tools := map[string]handler{}
	if s.SnapshotFile == "" || s.FS == nil {
		return tools
	}
	data, err := s.FS.ReadFileLimited(s.SnapshotFile, snapshot.MaxBytes+1)
	if err != nil {
		return tools
	}
	now := time.Now()
	snap, err := snapshot.Decode(data, now)
	if err != nil || now.Sub(snap.CollectedAt) > snapshot.MaxAge {
		return tools
	}
	meta := sampleInfo{Available: true, CollectedAt: &snap.CollectedAt, Age: int64(now.Sub(snap.CollectedAt) / time.Second)}
	smart, nvme := s.installed(snapshot.Smartctl), s.installed(snapshot.NVMe)
	disks := slices.DeleteFunc(snap.Disks, func(d snapshot.Disk) bool {
		return d.Health == "unavailable" || !(smart && d.Source == "smartctl" || nvme && d.Source == "nvme")
	})
	if len(disks) > 0 {
		tools["get_disk_smart"] = func(_ context.Context, args map[string]any) (any, error) { return diskSmart(disks, meta, args) }
	}
	add := func(name, path, field string, value any, hasData, sampled bool) {
		if !hasData || !s.installed(path) {
			return
		}
		tools[name] = func(_ context.Context, args map[string]any) (any, error) {
			if len(args) != 0 {
				return nil, errors.New("this diagnostic takes no arguments")
			}
			result := map[string]any{field: value, "available": true, "stale": false, "collected_at": meta.CollectedAt, "age_seconds": meta.Age}
			if sampled {
				result["sample_seconds"] = 1
			}
			return result, nil
		}
	}
	add("get_hardware_sensors", snapshot.Sensors, "sensors", snap.Sensors, len(snap.Sensors) > 0, false)
	add("get_disk_io", snapshot.IOStat, "disks", snap.DiskIO, len(snap.DiskIO) > 0, true)
	add("get_cpu_usage", snapshot.MPStat, "cpus", snap.CPUs, len(snap.CPUs) > 0, true)
	add("get_vm_activity", snapshot.VMStat, "activity", snap.VM, snap.VM != nil, true)
	add("get_numa_stats", snapshot.NUMAStat, "nodes", snap.NUMA, len(snap.NUMA) > 0, false)
	add("get_cpu_topology", snapshot.LSCPU, "cpus", snap.Topology, len(snap.Topology) > 0, false)
	add("get_disk_geometry", snapshot.LSBlk, "disks", snap.Geometry, len(snap.Geometry) > 0, false)
	return tools
}

func diskSmart(disks []snapshot.Disk, meta sampleInfo, args map[string]any) (any, error) {
	var device string
	if len(args) != 0 {
		name, ok := args["device"].(string)
		if !ok || len(args) != 1 || !snapshot.ValidDevice(name) {
			return nil, errors.New("expected an exact disk name such as /dev/nvme0n1")
		}
		device = name
	}
	return selectDisk(disks, meta, device)
}

type diskReport struct {
	sampleInfo
	Disks []snapshot.Disk `json:"disks"`
}

func selectDisk(disks []snapshot.Disk, meta sampleInfo, device string) (any, error) {
	meta.Available = false
	for _, disk := range disks {
		usable := disk.Health != "standby" && disk.Health != "unavailable"
		if device == disk.Device {
			meta.Available = usable
			return struct {
				sampleInfo
				snapshot.Disk
			}{meta, disk}, nil
		}
		meta.Available = meta.Available || usable
	}
	if device != "" {
		return nil, errors.New("device absent from hardware snapshot")
	}
	if disks == nil {
		disks = []snapshot.Disk{}
	}
	return diskReport{meta, disks}, nil
}
