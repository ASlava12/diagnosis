package diag

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
)

// DiskSmart returns SMART and health data for a specific block device.
func (s *Service) DiskSmart(ctx context.Context, rawArgs map[string]any) (any, error) {
	args := normalizeArgs(rawArgs)
	device, err := validateDeviceArg(getString(args, "device"))
	if err != nil {
		return nil, err
	}
	if s.Runner == nil {
		return nil, fmt.Errorf("command runner is not configured")
	}

	result := map[string]any{
		"device":       device,
		"sources":      []string{},
		"errors":       []string{},
		"temperatures": []map[string]any{},
	}

	isNVMe := strings.HasPrefix(filepath.Base(device), "nvme")

	if isNVMe {
		if out, err := s.Runner.NVMeSmartLogJSON(ctx, device); err == nil {
			var smartData map[string]any
			if err := json.Unmarshal(truncateBytes(out, s.Limits.MaxOutputBytes), &smartData); err == nil {
				result["nvme_smart_log"] = smartData
				result["sources"] = append(result["sources"].([]string), "nvme smart-log --output-format=json")
				var tempVal any
				if tv, ok := smartData["temperature"]; ok {
					tempVal = tv
				} else if tv, ok := smartData["compound_temperature_1"]; ok {
					tempVal = tv
				}
				if tempVal != nil {
					if tf, ok2 := toFloat(tempVal); ok2 && tf > 0 {
						result["temperatures"] = append(result["temperatures"].([]map[string]any), map[string]any{
							"name":    "nvme_smart_temperature",
							"celsius": nvmeTempC(tf),
							"source":  "nvme smart-log",
						})
					}
				}
			} else {
				result["errors"] = append(result["errors"].([]string), fmt.Sprintf("nvme smart-log json parse: %v", err))
			}
		} else {
			result["errors"] = append(result["errors"].([]string), fmt.Sprintf("nvme smart-log: %v", err))
		}
	}

	if out, err := s.Runner.SmartCTLAll(ctx, device); err == nil {
		var smartctlData map[string]any
		if err := json.Unmarshal(truncateBytes(out, s.Limits.MaxOutputBytes), &smartctlData); err == nil {
			result["smartctl"] = smartctlData
			result["sources"] = append(result["sources"].([]string), "smartctl --all --json=s")
			if temp := extractSmartCTLTemperature(smartctlData); len(temp) > 0 {
				result["temperatures"] = append(result["temperatures"].([]map[string]any), temp...)
			}
			if smartctlData["smart_status"] != nil {
				result["smart_status"] = smartctlData["smart_status"]
			}
			if smartctlData["power_on_time"] != nil {
				result["power_on_time"] = smartctlData["power_on_time"]
			}
			if smartctlData["temperature"] != nil {
				result["temperature"] = smartctlData["temperature"]
			}
		} else {
			result["errors"] = append(result["errors"].([]string), fmt.Sprintf("smartctl json parse: %v", err))
		}
	} else {
		result["errors"] = append(result["errors"].([]string), fmt.Sprintf("smartctl: %v", err))
	}

	if s.Runner != nil {
		if out, err := s.Runner.HDDTemp(ctx, device); err == nil && strings.TrimSpace(out) != "" {
			result["hddtemp"] = out
			result["sources"] = append(result["sources"].([]string), "hddtemp --unit=C")
		}
	}

	return result, nil
}

func extractSmartCTLTemperature(d map[string]any) []map[string]any {
	out := []map[string]any{}
	if tempObj, ok := d["temperature"].(map[string]any); ok {
		if cv, ok := toFloat(tempObj["current"]); ok && cv > 0 {
			out = append(out, map[string]any{
				"name":    "smartctl_current",
				"celsius": cv,
				"source":  "smartctl --all",
			})
		}
	}
	if attrs, ok := d["ata_smart_attributes"].(map[string]any); ok {
		if table, ok := attrs["table"].([]any); ok {
			for _, row := range table {
				m, ok := mapAny(row)
				if !ok {
					continue
				}
				id := stringAny(m["id"])
				name := strings.ToLower(stringAny(m["name"]))
				if id == "190" || id == "194" || strings.Contains(name, "temp") {
					if r, ok2 := m["raw_value"].(map[string]any); ok2 {
						if v, ok3 := toFloat(r["value"]); ok3 && v > 0 {
							out = append(out, map[string]any{
								"name":    fmt.Sprintf("smartctl_attr_%s", name),
								"celsius": v,
								"source":  "smartctl --all",
							})
						}
					}
				}
			}
		}
	}
	return out
}

// nvmeSmartTemperatureCelsius converts an NVMe smart-log temperature field to
// Celsius. The field is spec'd in Kelvin; some drives and nvme-cli versions
// report small values that are already Celsius. Treat anything >= 200 as
// Kelvin and convert; treat < 200 as already-Celsius. Clamp to a sane range.
func nvmeSmartTemperatureCelsius(raw float64) (float64, bool) {
	if raw < 0 {
		return 0, false
	}
	c := raw
	if raw >= 200 {
		c = raw - 273.15
	}
	if c < -50 || c > 200 {
		return 0, false
	}
	return c, true
}

// nvmeTempC returns the Celsius temperature for an nvme smart-log temp field.
// NVMe spec exposes the field in Kelvin; some drives report small values that
// are already Celsius. Convert large values, keep the raw when out of range.
func nvmeTempC(raw float64) float64 {
	if c, ok := nvmeSmartTemperatureCelsius(raw); ok {
		return c
	}
	return raw
}
