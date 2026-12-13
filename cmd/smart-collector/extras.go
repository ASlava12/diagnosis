package main

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/ASlava12/diagnosis/internal/snapshot"
)

type reading = snapshot.Reading

func csvNumbers(line string, keys ...string) reading {
	fields := strings.Split(line, ",")
	if len(fields) != len(keys) {
		return nil
	}
	row := reading{}
	for i, key := range keys {
		if key == "" {
			continue
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(fields[i]), 64)
		if err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
			row[key] = v
		}
	}
	return row
}

func parseExtra(name string, b []byte) []reading {
	var rows []reading
	text := strings.TrimSpace(string(b))
	if name == "get_gpu_amd" {
		var cards map[string]map[string]any
		if json.Unmarshal(b, &cards) != nil {
			return nil
		}
		for id, card := range cards {
			idx, err := strconv.Atoi(strings.TrimPrefix(id, "card"))
			if err != nil {
				continue
			}
			row := reading{"index": float64(idx)}
			for key, v := range card {
				var field string
				switch key {
				case "GPU use (%)":
					field = "util_percent"
				case "Temperature (Sensor edge) (C)":
					field = "temperature_c"
				case "VRAM Total Memory (B)":
					field = "total_bytes"
				case "VRAM Total Used Memory (B)":
					field = "used_bytes"
				default:
					continue
				}
				switch val := v.(type) {
				case string:
					if f, ok := csvNumbers(val, field)[field]; ok {
						row[field] = f
					}
				case float64:
					row[field] = val
				}
			}
			if len(row) > 1 {
				rows = append(rows, row)
			}
		}
		return rows
	}
	var headers []string
	var memory bool
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		var row reading
		switch name {
		case "get_gpu_nvidia":
			row = csvNumbers(line, "index", "util_percent", "temperature_c", "used_mib", "total_mib", "power_w")
			if len(row) < 2 {
				continue
			}
		case "get_zfs_pools":
			if len(f) != 5 {
				continue
			}
			row = csvNumbers(strings.Join(f[:4], ","), "size_bytes", "allocated_bytes", "free_bytes", "capacity_percent")
			if len(row) == 0 {
				continue
			}
			row["online"] = 0
			if f[4] == "ONLINE" {
				row["online"] = 1
			}
		case "get_clock_sync":
			if len(strings.Split(line, ",")) >= 13 {
				row = csvNumbers(strings.Join(strings.Split(line, ",")[:13], ","), "", "stratum", "", "offset_seconds", "last_offset_seconds", "rms_offset_seconds", "frequency_ppm", "", "", "root_delay_seconds", "root_dispersion_seconds", "update_seconds", "")
			}
		case "get_pci_inventory":
			if len(f) < 3 {
				continue
			}
			class, e := strconv.ParseUint(strings.TrimSuffix(f[1], ":"), 16, 16)
			vendor, device, ok := strings.Cut(f[2], ":")
			v, e1 := strconv.ParseUint(vendor, 16, 16)
			d, e2 := strconv.ParseUint(device, 16, 16)
			if ok && e == nil && e1 == nil && e2 == nil {
				row = reading{"class": float64(class), "vendor": float64(v), "device": float64(d)}
			}
		case "get_dmi_memory":
			if line == "Memory Device" {
				memory = true
			}
			if memory && len(f) == 3 && f[0] == "Size:" && (f[2] == "MB" || f[2] == "GB") {
				row = csvNumbers(f[1], "size_mib")
				if f[2] == "GB" && len(row) > 0 {
					row["size_mib"] *= 1024
				}
				memory = false
			}
		case "get_ipmi_sensors":
			parts := strings.Split(line, "|")
			if len(parts) < 4 {
				continue
			}
			key := map[string]string{"degrees C": "temperature_c", "RPM": "fan_rpm", "Volts": "voltage_v", "Watts": "power_w"}[strings.TrimSpace(parts[2])]
			if key != "" {
				row = csvNumbers(parts[1], key)
			}
		case "get_cpu_power":
			if strings.Contains(line, "Busy%") {
				headers = f
				continue
			}
			if len(f) == len(headers) {
				row = reading{}
				for i, k := range headers {
					key := map[string]string{"Busy%": "busy_percent", "Bzy_MHz": "busy_mhz", "PkgWatt": "package_w", "PkgTmp": "temperature_c"}[k]
					if key != "" {
						if v, ok := csvNumbers(f[i], key)[key]; ok {
							row[key] = v
						}
					}
				}
			}
		case "get_md_details":
			k, v, _ := strings.Cut(line, "=")
			if k == "MD_DEVICES" {
				row = csvNumbers(v, "member_count")
			}
		}
		if len(row) > 0 {
			rows = append(rows, row)
		}
		if len(rows) >= 128 {
			break
		}
	}
	return rows
}

func extras(invoke command) map[string][]reading {
	out := map[string][]reading{}
	for name, args := range map[string][]string{
		"get_gpu_nvidia":    {"--query-gpu=index,utilization.gpu,temperature.gpu,memory.used,memory.total,power.draw", "--format=csv,noheader,nounits"},
		"get_gpu_amd":       {"--showuse", "--showtemp", "--showmeminfo", "vram", "--json"},
		"get_zfs_pools":     {"list", "-Hp", "-o", "size,allocated,free,capacity,health"},
		"get_clock_sync":    {"-n", "-c", "-h", "/run/chrony/chronyd.sock", "tracking"},
		"get_pci_inventory": {"-n"},
		"get_dmi_memory":    {"--type", "17"},
		"get_ipmi_sensors":  {"-I", "open", "sensor", "list"},
		"get_cpu_power":     {"--quiet", "--Summary", "--show", "Busy%,Bzy_MHz,PkgWatt,PkgTmp", "--interval", "1", "--num_iterations", "1"},
	} {
		path := snapshot.Utility[name]
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
			continue
		}
		if b, code := invoke(path, args...); code == 0 {
			if rows := parseExtra(name, b); len(rows) > 0 {
				out[name] = rows
			}
		}
	}
	for _, cfg := range []struct{ name, dir, pattern string }{
		{"get_network_drivers", "/sys/class/net", `^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,14}$`},
		{"get_md_details", "/sys/block", `^md[0-9]+$`},
	} {
		path := snapshot.Utility[cfg.name]
		if _, err := os.Stat(path); err != nil {
			continue
		}
		re := regexp.MustCompile(cfg.pattern)
		entries, _ := os.ReadDir(cfg.dir)
		for _, e := range entries {
			if !re.MatchString(e.Name()) || e.Name() == "lo" {
				continue
			}
			if cfg.name == "get_network_drivers" {
				index, _ := os.ReadFile(filepath.Join(cfg.dir, e.Name(), "ifindex"))
				row := csvNumbers(string(index), "ifindex")
				if len(row) == 0 {
					continue
				}
				if b, code := invoke(path, "-S", e.Name()); code == 0 {
					for _, line := range strings.Split(string(b), "\n") {
						key, value, _ := strings.Cut(strings.TrimSpace(line), ":")
						switch key {
						case "rx_errors", "tx_errors", "rx_crc_errors", "rx_missed_errors", "rx_dropped", "tx_dropped", "rx_no_buffer_count", "rx_packets", "tx_packets":
							if n := number(strings.TrimSpace(value)); n != nil {
								row[key] = float64(*n)
							}
						}
					}
				}
				if len(row) > 1 {
					out[cfg.name] = append(out[cfg.name], row)
				}
			} else if b, code := invoke(path, "--detail", "--export", "/dev/"+e.Name()); code == 0 {
				rows := parseExtra(cfg.name, b)
				if len(rows) > 0 {
					n, _ := strconv.Atoi(e.Name()[2:])
					rows[0]["md_index"] = float64(n)
					out[cfg.name] = append(out[cfg.name], rows[0])
				}
			}
			if len(out[cfg.name]) >= 32 {
				break
			}
		}
	}
	return out
}
