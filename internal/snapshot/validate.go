package snapshot

import (
	"encoding/json/v2"
	"math"
	"slices"
	"strings"
	"time"
)

// Each collector has its own schema. Never infer the producer from the data.
func DecodeStatus(b []byte, path string, now time.Time) (Status, error) {
	var s Status
	if len(b) > MaxBytes || json.Unmarshal(b, &s, json.RejectUnknownMembers(true)) != nil ||
		s.Time.IsZero() || s.Time.After(now) || now.Sub(s.Time) > 5*time.Minute {
		return Status{}, ErrInvalid
	}
	switch path {
	case DockerFile:
		if s.Volumes != nil || s.Vdevs != nil || s.Manager != "" || s.Units != nil || s.Readings != nil || len(s.Containers) > 512 {
			return Status{}, ErrInvalid
		}
		seen := map[string]bool{}
		for _, c := range s.Containers {
			if !ContainerID.MatchString(c.ID) || seen[c.ID] || c.Name != "" && !Label.MatchString(c.Name) || c.Restarts < 0 ||
				!slices.Contains([]string{"dead", "running", "restarting", "stopped", "paused"}, c.State) ||
				!slices.Contains([]string{"", "starting", "unhealthy", "healthy"}, c.Health) {
				return Status{}, ErrInvalid
			}
			seen[c.ID] = true
		}
	case StatusFile:
		if len(s.Volumes) > 128 || len(s.Vdevs) > 128 {
			return Status{}, ErrInvalid
		}
		for _, v := range s.Volumes {
			if !v.Valid() {
				return Status{}, ErrInvalid
			}
		}
		for _, v := range s.Vdevs {
			if !v.Valid() {
				return Status{}, ErrInvalid
			}
		}
		if s.Containers != nil || len(s.Units) > 1024 || !slices.Contains([]string{"", "systemd", "sysv", "upstart", "openrc"}, s.Manager) {
			return Status{}, ErrInvalid
		}
		for _, u := range s.Units {
			if !Label.MatchString(u.Name) || len(u.Runlevels) > 4 || (s.Manager != "sysv" && len(u.Runlevels) > 0) {
				return Status{}, ErrInvalid
			}
			if s.Manager == "sysv" {
				if u.State != "unknown" {
					return Status{}, ErrInvalid
				}
				for i, l := range u.Runlevels {
					if len(l) != 1 || l < "2" || l > "5" || i > 0 && l <= u.Runlevels[i-1] {
						return Status{}, ErrInvalid
					}
				}
			} else if !slices.Contains([]string{"active", "inactive", "activating", "deactivating", "reloading", "failed", "maintenance", "refreshing"}, u.State) {
				return Status{}, ErrInvalid
			}
		}
		for name, rows := range s.Readings {
			keys, ok := readingFields[name]
			if !ok || len(rows) == 0 || len(rows) > 128 {
				return Status{}, ErrInvalid
			}
			allowed := strings.Fields(keys)
			for _, row := range rows {
				if len(row) == 0 {
					return Status{}, ErrInvalid
				}
				for k, v := range row {
					if !slices.Contains(allowed, k) || !validReading(k, v) {
						return Status{}, ErrInvalid
					}
				}
			}
		}
	default:
		return Status{}, ErrInvalid
	}
	return s, nil
}

var readingFields = map[string]string{
	"get_gpu_nvidia":      "index util_percent temperature_c used_mib total_mib power_w",
	"get_gpu_amd":         "index util_percent temperature_c used_bytes total_bytes",
	"get_zfs_pools":       "size_bytes allocated_bytes free_bytes capacity_percent online",
	"get_clock_sync":      "stratum offset_seconds last_offset_seconds rms_offset_seconds frequency_ppm root_delay_seconds root_dispersion_seconds update_seconds",
	"get_pci_inventory":   "class vendor device",
	"get_dmi_memory":      "size_mib",
	"get_ipmi_sensors":    "temperature_c fan_rpm voltage_v power_w",
	"get_cpu_power":       "busy_percent busy_mhz package_w temperature_c",
	"get_network_drivers": "ifindex rx_errors tx_errors rx_crc_errors rx_missed_errors rx_dropped tx_dropped rx_no_buffer_count rx_packets tx_packets",
	"get_md_details":      "member_count md_index",
}

func validReading(k string, v float64) bool {
	switch k {
	case "temperature_c":
		return v >= -273.15 && v <= 1000
	case "voltage_v", "frequency_ppm", "offset_seconds", "last_offset_seconds", "root_delay_seconds":
		return math.Abs(v) <= 1e12
	case "online":
		return v == 0 || v == 1
	case "class", "vendor", "device", "index":
		return v >= 0 && v <= 65535 && math.Trunc(v) == v
	case "stratum":
		return v >= 0 && v <= 16 && math.Trunc(v) == v
	}
	if strings.HasSuffix(k, "_percent") {
		return v >= 0 && v <= 100
	}
	return v >= 0 && v <= math.MaxUint64
}
