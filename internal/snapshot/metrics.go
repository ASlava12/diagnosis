package snapshot

import "regexp"

// Locations are shared by the collector and the read-only presence check.
// They cannot be supplied by an MCP request or by the snapshot file.
const (
	Smartctl = "/usr/sbin/smartctl"
	NVMe     = "/usr/sbin/nvme"
	Sensors  = "/usr/bin/sensors"
	IOStat   = "/usr/bin/iostat"
	MPStat   = "/usr/bin/mpstat"
	VMStat   = "/usr/bin/vmstat"
	NUMAStat = "/usr/bin/numastat"
	LSCPU    = "/usr/bin/lscpu"
	LSBlk    = "/usr/bin/lsblk"
)

type DiskIO struct {
	Device    string   `json:"device"`
	ReadKiB   *float64 `json:"read_kib_s,omitempty"`
	WriteKiB  *float64 `json:"write_kib_s,omitempty"`
	ReadWait  *float64 `json:"read_wait_ms,omitempty"`
	WriteWait *float64 `json:"write_wait_ms,omitempty"`
	Queue     *float64 `json:"queue_depth,omitempty"`
	Util      *float64 `json:"util_percent,omitempty"`
}
type CPUUsage struct {
	CPU    int      `json:"cpu"`
	User   *float64 `json:"user_percent,omitempty"`
	System *float64 `json:"system_percent,omitempty"`
	IOWait *float64 `json:"io_wait_percent,omitempty"`
	Idle   float64  `json:"idle_percent"`
}
type VMActivity struct {
	Runnable   uint64 `json:"runnable"`
	Blocked    uint64 `json:"blocked"`
	SwapIn     uint64 `json:"swap_in_kib_s"`
	SwapOut    uint64 `json:"swap_out_kib_s"`
	Interrupts uint64 `json:"interrupts_s"`
	Switches   uint64 `json:"context_switches_s"`
}
type NUMA struct {
	Node  int    `json:"node"`
	Hit   uint64 `json:"hits"`
	Miss  uint64 `json:"misses"`
	Local uint64 `json:"local_node"`
	Other uint64 `json:"other_node"`
}
type CPU struct {
	CPU    int `json:"cpu"`
	Core   int `json:"core"`
	Socket int `json:"socket"`
	Node   int `json:"node"`
}
type Geometry struct {
	Device     string `json:"device"`
	Logical    uint64 `json:"logical_sector_bytes"`
	Physical   uint64 `json:"physical_sector_bytes"`
	MinIO      uint64 `json:"min_io_bytes"`
	OptimalIO  uint64 `json:"optimal_io_bytes"`
	DiscardMax uint64 `json:"discard_max_bytes"`
}
type Metrics struct {
	DiskIO   []DiskIO    `json:"disk_io,omitempty"`
	CPUs     []CPUUsage  `json:"cpu_usage,omitempty"`
	VM       *VMActivity `json:"vm_activity,omitempty"`
	NUMA     []NUMA      `json:"numa,omitempty"`
	Topology []CPU       `json:"cpu_topology,omitempty"`
	Geometry []Geometry  `json:"disk_geometry,omitempty"`
}

var blockName = regexp.MustCompile(`^(sd[a-z]+|hd[a-z]|x?vd[a-z]+|nvme[0-9]+n[0-9]+|mmcblk[0-9]+|dm-[0-9]+|md[0-9]+)$`)

func BlockName(name string) bool { return len(name) <= 64 && blockName.MatchString(name) }

func (m Metrics) valid() bool {
	if len(m.DiskIO) > 128 || len(m.Geometry) > 128 || len(m.CPUs) > 512 || len(m.Topology) > 512 || len(m.NUMA) > 128 {
		return false
	}
	for _, d := range m.DiskIO {
		for _, value := range []*float64{d.ReadKiB, d.WriteKiB, d.ReadWait, d.WriteWait, d.Queue} {
			if value != nil && !validReading("rate", *value) {
				return false
			}
		}
		if !BlockName(d.Device) || d.Util != nil && !validReading("util_percent", *d.Util) {
			return false
		}
	}
	for _, cpu := range m.CPUs {
		if cpu.CPU < -1 {
			return false
		}
		for _, value := range []*float64{cpu.User, cpu.System, cpu.IOWait, &cpu.Idle} {
			if value != nil && !validReading("cpu_percent", *value) {
				return false
			}
		}
	}
	for _, d := range m.Geometry {
		if !BlockName(d.Device) {
			return false
		}
	}
	return true
}
