package snapshot

import (
	"regexp"
	"time"
)

// All utility arguments are fixed in the collectors. Only typed fields cross
// the boundary into the MCP process.
const (
	StatusDir  = "/run/diagnosis-status"
	DockerDir  = "/run/diagnosis-docker"
	StatusFile = StatusDir + "/status.json"
	DockerFile = DockerDir + "/status.json"
	Initctl    = "/sbin/initctl"
	Systemctl  = "/usr/bin/systemctl"
)

var Utility = map[string]string{
	"get_gpu_nvidia": "/usr/bin/nvidia-smi", "get_gpu_amd": "/usr/bin/rocm-smi",
	"get_zfs_pools": Zpool, "get_clock_sync": "/usr/bin/chronyc",
	"get_pci_inventory": "/usr/bin/lspci", "get_network_drivers": "/usr/sbin/ethtool",
	"get_dmi_memory": "/usr/sbin/dmidecode", "get_ipmi_sensors": "/usr/bin/ipmitool",
	"get_cpu_power": "/usr/bin/turbostat", "get_md_details": "/usr/sbin/mdadm",
}

type Unit struct {
	Runlevels []string `json:"enabled_runlevels,omitempty"`
	Name      string   `json:"name"`
	State     string   `json:"state"`
	Restarts  uint64   `json:"restarts"`
	Memory    *uint64  `json:"memory_bytes,omitempty"`
	CPU       *uint64  `json:"cpu_ns,omitempty"`
	Tasks     *uint64  `json:"tasks,omitempty"`
}
type Container struct {
	ID       string `json:"id"`
	Name     string `json:"name,omitempty"`
	State    string `json:"state"`
	Health   string `json:"health,omitempty"`
	Restarts int    `json:"restarts"`
	OOM      bool   `json:"oom_killed"`
}
type Reading map[string]float64
type Status struct {
	Volumes    []Volume             `json:"volumes,omitempty"`
	Vdevs      []Vdev               `json:"vdevs,omitempty"`
	Truncated  bool                 `json:"truncated,omitempty"`
	Manager    string               `json:"manager,omitempty"`
	Time       time.Time            `json:"collected_at"`
	Units      []Unit               `json:"units,omitempty"`
	Containers []Container          `json:"containers,omitempty"`
	Readings   map[string][]Reading `json:"readings,omitempty"`
}

var Label = regexp.MustCompile(`^[a-zA-Z0-9_.@:-]{1,160}$`)
var ContainerID = regexp.MustCompile(`^[0-9a-f]{64}$`)
