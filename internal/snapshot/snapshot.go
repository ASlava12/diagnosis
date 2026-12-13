// Package snapshot defines the data shared by the standalone collector and MCP.
// It has no dependency on the command runner.
package snapshot

import (
	"encoding/json/v2"
	"errors"
	"regexp"
	"time"
)

const (
	Directory  = "/run/diagnosis"
	File       = Directory + "/smart.json"
	MaxBytes   = 256 << 10
	MaxDevices = 32
	MaxSensors = 256
	MaxAge     = 30 * time.Minute
)

var device = regexp.MustCompile(`^/dev/(sd[a-z]+|hd[a-z]|nvme[0-9]+n[0-9]+)$`)

func ValidDevice(name string) bool { return len(name) <= 64 && device.MatchString(name) }

type Snapshot struct {
	Metrics
	Version     int       `json:"version"`
	CollectedAt time.Time `json:"collected_at"`
	Disks       []Disk    `json:"disks"`
	Sensors     []Sensor  `json:"sensors"`
}

type Disk struct {
	Device        string   `json:"device"`
	Source        string   `json:"source,omitempty"`
	Health        string   `json:"health"`
	Temperature   *float64 `json:"temperature_c,omitempty"`
	Hours         *uint64  `json:"power_on_hours,omitempty"`
	Cycles        *uint64  `json:"power_cycles,omitempty"`
	Wear          *uint64  `json:"percentage_used,omitempty"`
	Spare         *uint64  `json:"available_spare_percent,omitempty"`
	MediaErrors   *uint64  `json:"media_errors,omitempty"`
	Warning       *uint64  `json:"critical_warning,omitempty"`
	Written       *uint64  `json:"data_units_written,omitempty"`
	Read          *uint64  `json:"data_units_read,omitempty"`
	Reallocated   *uint64  `json:"reallocated_sectors,omitempty"`
	Pending       *uint64  `json:"pending_sectors,omitempty"`
	Uncorrectable *uint64  `json:"offline_uncorrectable,omitempty"`
}

type Sensor struct {
	Chip    int     `json:"chip_index"`
	Channel int     `json:"channel"`
	Kind    string  `json:"kind"`
	Value   float64 `json:"value"`
}

var ErrInvalid = errors.New("invalid hardware snapshot")

func Decode(b []byte, now time.Time) (Snapshot, error) {
	var s Snapshot
	if len(b) > MaxBytes || json.Unmarshal(b, &s, json.RejectUnknownMembers(true)) != nil || !s.Metrics.valid() || s.Version != 1 || s.CollectedAt.IsZero() || s.CollectedAt.After(now) || len(s.Disks) > MaxDevices || len(s.Sensors) > MaxSensors {
		return Snapshot{}, ErrInvalid
	}
	seen := map[string]bool{}
	for _, d := range s.Disks {
		if !ValidDevice(d.Device) || seen[d.Device] ||
			d.Temperature != nil && !validReading("temperature_c", *d.Temperature) ||
			d.Spare != nil && *d.Spare > 100 || d.Wear != nil && *d.Wear > 255 || d.Warning != nil && *d.Warning > 255 {
			return Snapshot{}, ErrInvalid
		}
		seen[d.Device] = true
		switch d.Health {
		case "passed", "failed", "warning", "unknown", "standby", "unavailable":
		default:
			return Snapshot{}, ErrInvalid
		}
		switch d.Source {
		case "smartctl", "nvme", "":
		default:
			return Snapshot{}, ErrInvalid
		}
	}
	for _, v := range s.Sensors {
		if v.Chip < 0 || v.Channel < 0 || !validReading(v.Kind, v.Value) {
			return Snapshot{}, ErrInvalid
		}
		switch v.Kind {
		case "temperature_c", "fan_rpm", "voltage_v":
		default:
			return Snapshot{}, ErrInvalid
		}
	}
	return s, nil
}
