package diag

import (
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var interfaceName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,14}$`)

type byteCounts struct{ rx, tx uint64 }
type networkPoint struct {
	at               time.Time
	links            map[string]byteCounts
	retrans, out     uint64
	valid, truncated bool
}

func (s *Service) networkPoint(dev string) *networkPoint {
	p := &networkPoint{at: time.Now(), links: map[string]byteCounts{}}
	stats := s.tcpStats()
	retrans, a := stats["RetransSegs"].(uint64)
	out, b := stats["OutSegs"].(uint64)
	p.retrans, p.out, p.valid = retrans, out, a && b
	for line := range strings.SplitSeq(dev, "\n") {
		name, row, ok := strings.Cut(line, ":")
		name = strings.TrimSpace(name)
		if !ok || name == "lo" || !interfaceName.MatchString(name) {
			continue
		}
		f := strings.Fields(row)
		if len(f) < 9 {
			continue
		}
		rx, e1 := strconv.ParseUint(f[0], 10, 64)
		tx, e2 := strconv.ParseUint(f[8], 10, 64)
		if e1 != nil || e2 != nil {
			continue
		}
		if len(p.links) >= 64 {
			p.truncated = true
			break
		}
		p.links[strings.Clone(name)] = byteCounts{rx, tx}
	}
	return p
}

func (s *Service) interval() (*networkPoint, *networkPoint, float64) {
	r := s.history
	if r == nil {
		return nil, nil, 0
	}
	r.Lock()
	defer r.Unlock()
	a, b := r.previous, r.latest
	if a == nil || b == nil || !b.at.After(a.at) || time.Since(b.at) > 30*time.Second {
		return nil, nil, 0
	}
	return a, b, b.at.Sub(a.at).Seconds()
}

func (s *Service) retransmissions() result {
	a, b, dt := s.interval()
	if dt <= 0 || !a.valid || !b.valid || a.retrans > b.retrans || a.out > b.out {
		return nil
	}
	return result{"window_seconds": dt, "retransmitted_segments": b.retrans - a.retrans, "out_segments": b.out - a.out, "retransmits_per_second": float64(b.retrans-a.retrans) / dt}
}

func (s *Service) saturation() result {
	a, b, dt := s.interval()
	if dt <= 0 {
		return nil
	}
	var rows []result
	for _, name := range slices.Sorted(maps.Keys(b.links)) {
		end := b.links[name]
		begin, ok := a.links[name]
		if !ok || end.rx < begin.rx || end.tx < begin.tx {
			continue
		}
		speed, e := strconv.ParseUint(strings.TrimSpace(s.sys("class/net/"+name+"/speed")), 10, 32)
		if e != nil || speed == 0 || speed == 4294967295 {
			continue
		}
		rx, tx := 8*float64(end.rx-begin.rx)/dt, 8*float64(end.tx-begin.tx)/dt
		capacity := float64(speed) * 1e6
		rows = append(rows, result{"interface": safeLabel(name), "speed_mbps": speed, "rx_bps": rx, "tx_bps": tx, "rx_percent": 100 * rx / capacity, "tx_percent": 100 * tx / capacity})
	}
	if len(rows) == 0 {
		return nil
	}
	return result{"window_seconds": dt, "interfaces": rows, "truncated": a.truncated || b.truncated}
}

func (s *Service) socketPressure() result {
	data := s.socketStats()
	tcp, _ := data["TCP"].(result)
	pages, ok := tcp["mem"].(uint64)
	limits := strings.Fields(s.proc("sys/net/ipv4/tcp_mem"))
	if !ok || len(limits) != 3 {
		return nil
	}
	low, start, high := parseUint(limits[0]), parseUint(limits[1]), parseUint(limits[2])
	if start == 0 || high == 0 || low > start || start > high {
		return nil
	}
	return result{"tcp_memory_pages": pages, "low_pages": low, "pressure_pages": start, "high_pages": high, "above_pressure_threshold": pages >= start, "used_percent": pct(pages, high)}
}

func (s *Service) linkGroups(bond bool) result {
	names, more, _ := s.FS.readNames(filepath.Join(s.BaseSys, "class/net"), 512)
	var rows []result
	for _, name := range names {
		if !interfaceName.MatchString(name) {
			continue
		}
		base := "class/net/" + name + "/"
		var members []string
		row := result{"interface": safeLabel(name)}
		if bond {
			mode := strings.Fields(s.sys(base + "bonding/mode"))
			if len(mode) == 0 || !interfaceName.MatchString(mode[0]) {
				continue
			}
			row["mode"] = mode[0]
			if active := strings.TrimSpace(s.sys(base + "bonding/active_slave")); interfaceName.MatchString(active) {
				row["active_slave"] = safeLabel(active)
			}
			members = strings.Fields(s.sys(base + "bonding/slaves"))
		} else {
			stp, e := strconv.ParseUint(strings.TrimSpace(s.sys(base+"bridge/stp_state")), 10, 8)
			if e != nil || stp > 2 {
				continue
			}
			row["stp_state"] = stp
			ports, truncated, err := s.FS.readNames(filepath.Join(s.BaseSys, base, "brif"), 128)
			if err != nil {
				continue
			}
			members = ports
			more = more || truncated
		}
		links := []result{}
		for _, member := range members {
			if !interfaceName.MatchString(member) {
				continue
			}
			if len(links) >= 128 {
				more = true
				break
			}
			link := result{"interface": safeLabel(member)}
			if state := strings.TrimSpace(s.sys("class/net/" + member + "/operstate")); interfaceName.MatchString(state) {
				link["state"] = state
			}
			if !bond {
				if state, e := strconv.ParseUint(strings.TrimSpace(s.sys(base+"brif/"+member+"/state")), 10, 8); e == nil && state <= 4 {
					link["bridge_state"] = state
				}
			}
			links = append(links, link)
		}
		row["members"] = links
		rows = append(rows, row)
		if len(rows) == 64 {
			more = true
			break
		}
	}
	if len(rows) == 0 {
		return nil
	}
	return result{"interfaces": rows, "truncated": more}
}
