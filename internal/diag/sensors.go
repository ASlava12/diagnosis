package diag

import (
	"context"
	"path/filepath"
	"strings"
)

// Temperatures returns thermal sensors from /sys.
func (s *Service) Temperatures(ctx context.Context) (any, error) {
	temps := []map[string]any{}
	sources := []string{}

	zones, err := s.FS.Glob(filepath.Join(s.BaseSys, "class", "thermal", "thermal_zone*", "temp"))
	if err == nil && len(zones) > 0 {
		sources = append(sources, "thermal_zone")
	}
	for _, zone := range zones {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dir := filepath.Dir(zone)
		val := parseSignedInt(s.readTrim(zone))
		if val <= 0 {
			continue
		}
		item := map[string]any{
			"name":     filepath.Base(dir),
			"source":   "thermal_zone",
			"type":     s.readTrim(filepath.Join(dir, "type")),
			"celsius":  float64(val) / 1000,
			"max":      divideSignedInt(s.readTrim(filepath.Join(dir, "policy", "max_state"))),
			"crit":     divideSignedInt(s.readTrim(filepath.Join(dir, "crit_temp"))),
			"passive":  divideSignedInt(s.readTrim(filepath.Join(dir, "passive"))),
			"trip":     divideSignedInt(s.readTrim(filepath.Join(dir, "trip_point_0_temp"))),
			"sys_path": dir,
		}
		temps = append(temps, compactMap(item))
	}

	hwmons, err := s.FS.Glob(filepath.Join(s.BaseSys, "class", "hwmon", "hwmon*", "temp*_input"))
	if err == nil && len(hwmons) > 0 {
		sources = append(sources, "hwmon")
	}
	for _, hm := range hwmons {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dir := filepath.Dir(hm)
		input := parseSignedInt(s.readTrim(hm))
		if input <= 0 {
			continue
		}
		name := filepath.Base(hm)
		name = strings.TrimSuffix(name, "_input")
		label := s.readTrim(filepath.Join(dir, name+"_label"))
		item := map[string]any{
			"name":      label,
			"source":    "hwmon",
			"celsius":   float64(input) / 1000,
			"max":       divideSignedInt(s.readTrim(filepath.Join(dir, name+"_max"))),
			"crit":      divideSignedInt(s.readTrim(filepath.Join(dir, name+"_crit"))),
			"hwmon_dir": filepath.Base(dir),
		}
		if item["name"] == "" {
			item["name"] = filepath.Base(dir) + "." + name
		}
		temps = append(temps, compactMap(item))
	}

	return map[string]any{
		"count":   len(temps),
		"temps":   temps,
		"sources": sources,
	}, nil
}

func parseSignedInt(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	f := parseFloat(s)
	return int64(f)
}

func divideSignedInt(s string) float64 {
	v := parseSignedInt(s)
	if v == 0 {
		return 0
	}
	return float64(v) / 1000
}

func compactMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		if v == nil {
			continue
		}
		if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
			continue
		}
		if f, ok := v.(float64); ok && f == 0 {
			continue
		}
		if i, ok := v.(int64); ok && i == 0 {
			continue
		}
		out[k] = v
	}
	return out
}
