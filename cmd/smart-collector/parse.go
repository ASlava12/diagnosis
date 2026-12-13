package main

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strconv"

	"github.com/ASlava12/diagnosis/internal/snapshot"
)

// Only copy known numeric fields. Raw JSON may contain serials, command
// lines, vendor strings, or messages that are unsafe to forward to MCP.
type nvmeLog struct {
	Warning     *uint64  `json:"critical_warning"`
	Spare       *uint64  `json:"available_spare"`
	Wear        *uint64  `json:"percentage_used"`
	Media       *uint64  `json:"media_errors"`
	Read        *uint64  `json:"data_units_read"`
	Written     *uint64  `json:"data_units_written"`
	Hours       *uint64  `json:"power_on_hours"`
	Cycles      *uint64  `json:"power_cycles"`
	Temperature *float64 `json:"temperature"`
}

func (n nvmeLog) apply(d *snapshot.Disk) {
	d.Warning = n.Warning
	d.Spare = n.Spare
	d.Wear = n.Wear
	d.MediaErrors = n.Media
	d.Read = n.Read
	d.Written = n.Written
	d.Hours = n.Hours
	d.Cycles = n.Cycles
	if n.Warning != nil {
		if *n.Warning != 0 {
			d.Health = "warning"
		} else {
			d.Health = "passed"
		}
	}
}

func parseNVMe(b []byte, dev string) (snapshot.Disk, bool) {
	var raw struct {
		nvmeLog
		Avail *uint64 `json:"avail_spare"`
		Used  *uint64 `json:"percent_used"`
	}
	if json.Unmarshal(b, &raw) != nil || raw.Warning == nil {
		return snapshot.Disk{}, false
	}
	if raw.Spare == nil {
		raw.Spare = raw.Avail
	}
	if raw.Wear == nil {
		raw.Wear = raw.Used
	}
	d := snapshot.Disk{Device: dev, Source: "nvme"}
	raw.apply(&d)
	if raw.Temperature != nil {
		t := *raw.Temperature
		if t >= 200 {
			t -= 273.15
		}
		if t >= -50 && t <= 150 {
			d.Temperature = &t
		}
	}
	return d, true
}

func parseSMART(b []byte, dev string) (snapshot.Disk, bool) {
	var raw struct {
		Status      struct{ Passed *bool }  `json:"smart_status"`
		Power       struct{ Hours *uint64 } `json:"power_on_time"`
		Cycles      *uint64                 `json:"power_cycle_count"`
		Temperature struct{ Current *float64 }
		NVMe        nvmeLog `json:"nvme_smart_health_information_log"`
		ATA         struct {
			Table []struct {
				ID  int
				Raw struct{ Value *uint64 }
			}
		} `json:"ata_smart_attributes"`
	}
	if json.Unmarshal(b, &raw) != nil {
		return snapshot.Disk{}, false
	}
	d := snapshot.Disk{Device: dev, Source: "smartctl", Health: "unknown"}
	raw.NVMe.apply(&d)
	if raw.Status.Passed != nil {
		if !*raw.Status.Passed {
			d.Health = "failed"
		} else if d.Health == "unknown" {
			d.Health = "passed"
		}
	}
	if raw.Power.Hours != nil {
		d.Hours = raw.Power.Hours
	}
	if raw.Cycles != nil {
		d.Cycles = raw.Cycles
	}
	d.Temperature = raw.Temperature.Current
	if d.Temperature == nil {
		d.Temperature = raw.NVMe.Temperature
	}
	for _, a := range raw.ATA.Table {
		switch a.ID {
		case 5:
			d.Reallocated = a.Raw.Value
		case 197:
			d.Pending = a.Raw.Value
		case 198:
			d.Uncorrectable = a.Raw.Value
		}
	}
	return d, d.Health != "unknown" || d.Hours != nil || d.Temperature != nil || d.Reallocated != nil || d.Pending != nil || d.Uncorrectable != nil
}

var channel = regexp.MustCompile(`^(temp|fan|in)([0-9]{1,4})_input$`)

func parseSensors(b []byte) []snapshot.Sensor {
	var chips map[string]map[string]json.RawMessage
	sensors := []snapshot.Sensor{}
	if json.Unmarshal(b, &chips) != nil {
		return sensors
	}
	for i, chip := range slices.Sorted(maps.Keys(chips)) {
		for _, label := range slices.Sorted(maps.Keys(chips[chip])) {
			var fields map[string]json.RawMessage
			if json.Unmarshal(chips[chip][label], &fields) != nil {
				continue
			}
			for _, field := range slices.Sorted(maps.Keys(fields)) {
				m := channel.FindStringSubmatch(field)
				if m == nil {
					continue
				}
				var value *float64
				if json.Unmarshal(fields[field], &value) != nil || value == nil {
					continue
				}
				index, _ := strconv.Atoi(m[2])
				kind := map[string]string{"temp": "temperature_c", "fan": "fan_rpm", "in": "voltage_v"}[m[1]]
				sensors = append(sensors, snapshot.Sensor{Chip: i, Channel: index, Kind: kind, Value: *value})
				if len(sensors) >= snapshot.MaxSensors {
					return sensors
				}
			}
		}
	}
	return sensors
}
