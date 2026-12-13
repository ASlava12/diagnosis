package main

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/ASlava12/diagnosis/internal/snapshot"
)

// These run only after capabilities have been dropped. Never pass through
// raw utility output, hostnames, labels, or fields selected by clients.
func collectMetrics(invoke command) snapshot.Metrics {
	var m snapshot.Metrics
	if b, status := invoke(snapshot.IOStat, "-d", "-x", "-k", "-o", "JSON", "1", "2"); status == 0 {
		m.DiskIO = parseIO(b)
	}
	if b, status := invoke(snapshot.MPStat, "-P", "ALL", "-o", "JSON", "1", "1"); status == 0 {
		m.CPUs = parseCPU(b)
	}
	if b, status := invoke(snapshot.VMStat, "-w", "1", "2"); status == 0 {
		m.VM = parseVM(b)
	}
	if b, status := invoke(snapshot.NUMAStat); status == 0 {
		m.NUMA = parseNUMA(b)
	}
	if b, status := invoke(snapshot.LSCPU, "-p=CPU,CORE,SOCKET,NODE"); status == 0 {
		m.Topology = parseTopology(b)
	}
	if b, status := invoke(snapshot.LSBlk, "-J", "-b", "-d", "-o", "KNAME,LOG-SEC,PHY-SEC,MIN-IO,OPT-IO,DISC-MAX"); status == 0 {
		m.Geometry = parseGeometry(b)
	}
	return m
}

type sample struct {
	Disk []struct {
		Name      string   `json:"disk_device"`
		Read      *float64 `json:"rkB/s"`
		Write     *float64 `json:"wkB/s"`
		ReadWait  *float64 `json:"r_await"`
		WriteWait *float64 `json:"w_await"`
		Queue     *float64 `json:"aqu-sz"`
		Util      *float64 `json:"util"`
	} `json:"disk"`
	CPUs []struct {
		CPU    string   `json:"cpu"`
		User   *float64 `json:"usr"`
		System *float64 `json:"sys"`
		Wait   *float64 `json:"iowait"`
		Idle   *float64 `json:"idle"`
	} `json:"cpu-load"`
}

func lastSample(b []byte, minSamples int) sample {
	var v struct {
		Sysstat struct {
			Hosts []struct{ Statistics []sample }
		}
	}
	if json.Unmarshal(b, &v) != nil || len(v.Sysstat.Hosts) != 1 {
		return sample{}
	}
	rows := v.Sysstat.Hosts[0].Statistics
	if len(rows) < minSamples {
		return sample{}
	}
	return rows[len(rows)-1]
}
func parseIO(b []byte) []snapshot.DiskIO {
	var rows []snapshot.DiskIO
	for _, d := range lastSample(b, 2).Disk {
		if !snapshot.BlockName(d.Name) || d.Util == nil && d.Read == nil && d.Write == nil {
			continue
		}
		rows = append(rows, snapshot.DiskIO{Device: d.Name, ReadKiB: d.Read, WriteKiB: d.Write, ReadWait: d.ReadWait, WriteWait: d.WriteWait, Queue: d.Queue, Util: d.Util})
		if len(rows) == 128 {
			break
		}
	}
	return rows
}
func parseCPU(b []byte) []snapshot.CPUUsage {
	var rows []snapshot.CPUUsage
	for _, c := range lastSample(b, 1).CPUs {
		id, err := strconv.Atoi(c.CPU)
		if err != nil || id < 0 || c.Idle == nil {
			continue
		}
		rows = append(rows, snapshot.CPUUsage{CPU: id, User: c.User, System: c.System, IOWait: c.Wait, Idle: *c.Idle})
		if len(rows) == 512 {
			break
		}
	}
	return rows
}

func parseVM(b []byte) *snapshot.VMActivity {
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) < 4 {
		return nil
	}
	names := strings.Fields(lines[1])
	values := strings.Fields(lines[len(lines)-1])
	if len(names) != len(values) {
		return nil
	}
	v := new(snapshot.VMActivity)
	required := map[string]*uint64{"r": &v.Runnable, "b": &v.Blocked, "si": &v.SwapIn, "so": &v.SwapOut, "in": &v.Interrupts, "cs": &v.Switches}
	for i, name := range names {
		if dest, ok := required[name]; ok {
			n, err := strconv.ParseUint(values[i], 10, 64)
			if err != nil {
				return nil
			}
			*dest = n
			delete(required, name)
		}
	}
	if len(required) != 0 {
		return nil
	}
	return v
}

func parseNUMA(b []byte) []snapshot.NUMA {
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	names := strings.Fields(lines[0])
	if len(names) == 0 || len(names) > 128 {
		return nil
	}
	rows := make([]snapshot.NUMA, len(names))
	for i, name := range names {
		id, err := strconv.Atoi(strings.TrimPrefix(name, "node"))
		if err != nil || id < 0 || !strings.HasPrefix(name, "node") {
			return nil
		}
		rows[i].Node = id
	}
	seen := map[string]bool{}
	for _, line := range lines[1:] {
		f := strings.Fields(line)
		if len(f) != len(rows)+1 {
			continue
		}
		for i, item := range f[1:] {
			n, err := strconv.ParseUint(item, 10, 64)
			if err != nil {
				return nil
			}
			switch f[0] {
			case "numa_hit":
				rows[i].Hit = n
			case "numa_miss":
				rows[i].Miss = n
			case "local_node":
				rows[i].Local = n
			case "other_node":
				rows[i].Other = n
			default:
				continue
			}
			seen[f[0]] = true
		}
	}
	if len(seen) != 4 {
		return nil
	}
	return rows
}

func parseTopology(b []byte) []snapshot.CPU {
	var rows []snapshot.CPU
	for _, line := range strings.Split(string(b), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, ",")
		if len(parts) != 4 {
			return nil
		}
		var row snapshot.CPU
		for i, dest := range []*int{&row.CPU, &row.Core, &row.Socket, &row.Node} {
			n, err := strconv.Atoi(parts[i])
			if err != nil || n < 0 {
				return nil
			}
			*dest = n
		}
		rows = append(rows, row)
		if len(rows) == 512 {
			break
		}
	}
	return rows
}

func parseGeometry(b []byte) []snapshot.Geometry {
	var v struct {
		Blockdevices []struct {
			Name     string `json:"kname"`
			Logical  uint64 `json:"log-sec"`
			Physical uint64 `json:"phy-sec"`
			Min      uint64 `json:"min-io"`
			Optimal  uint64 `json:"opt-io"`
			Max      uint64 `json:"disc-max"`
		}
	}
	if json.Unmarshal(b, &v) != nil {
		return nil
	}
	var rows []snapshot.Geometry
	for _, d := range v.Blockdevices {
		if !snapshot.BlockName(d.Name) || d.Logical == 0 || d.Physical == 0 {
			continue
		}
		rows = append(rows, snapshot.Geometry{Device: d.Name, Logical: d.Logical, Physical: d.Physical, MinIO: d.Min, OptimalIO: d.Optimal, DiscardMax: d.Max})
		if len(rows) == 128 {
			break
		}
	}
	return rows
}
