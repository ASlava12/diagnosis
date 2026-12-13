package diag

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

// Interfaces returns /sys/class/net summaries.
func (s *Service) Interfaces(ctx context.Context) (any, error) {
	root := filepath.Join(s.BaseSys, "class", "net")
	names, truncated, err := s.FS.readNames(root, 512)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(names))
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dir := filepath.Join(root, name)
		item := map[string]any{
			"name":      safeLabel(name),
			"ifindex":   parseUint(s.readTrim(filepath.Join(dir, "ifindex"))),
			"operstate": s.readTrim(filepath.Join(dir, "operstate")),
			"mtu":       parseSignedInt(s.readTrim(filepath.Join(dir, "mtu"))),
			"carrier":   s.readTrim(filepath.Join(dir, "carrier")) == "1",
		}
		if speed := s.readTrim(filepath.Join(dir, "speed")); speed != "" && speed != "-1" {
			item["speed_mbps"] = parseSignedInt(speed)
		}
		if tx, ok := s.readStats(filepath.Join(dir, "statistics", "tx_bytes")); ok {
			item["tx_bytes"] = tx
		}
		if rx, ok := s.readStats(filepath.Join(dir, "statistics", "rx_bytes")); ok {
			item["rx_bytes"] = rx
		}
		out = append(out, compactMap(item))
	}
	return map[string]any{"interfaces": out, "truncated": truncated, "count": len(out)}, nil
}

// NetworkSummary aggregates interface counters.
func (s *Service) NetworkSummary(ctx context.Context) (any, error) {
	res, err := s.Interfaces(ctx)
	if err != nil {
		return nil, err
	}
	m, ok := res.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("unexpected interface result")
	}
	var rx, tx uint64
	items := sliceAny(m["interfaces"])
	for _, item := range items {
		if im, ok := item.(map[string]any); ok {
			if v, ok := toFloat(im["rx_bytes"]); ok {
				rx += uint64(v)
			}
			if v, ok := toFloat(im["tx_bytes"]); ok {
				tx += uint64(v)
			}
		}
	}
	return map[string]any{"rx_bytes": rx, "tx_bytes": tx, "interfaces": m["count"], "truncated": m["truncated"]}, nil
}

func (s *Service) readStats(path string) (uint64, bool) {
	v := strings.TrimSpace(s.readTrim(path))
	if v == "" {
		return 0, false
	}
	u, err := strconv.ParseUint(v, 10, 64)
	if err != nil {
		return 0, false
	}
	return u, true
}

func parseFloatString(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, " C")
	s = strings.TrimSuffix(s, "°C")
	s = strings.Replace(s, " ", "", -1)
	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil
}
