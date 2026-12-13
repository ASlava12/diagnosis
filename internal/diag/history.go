package diag

import (
	"context"
	"github.com/ASlava12/diagnosis/internal/snapshot"
	"strings"
	"sync"
	"time"
)

type point struct {
	OOMPlusOne uint64 `json:"-"`
	Read       uint64 `json:"disk_read_bytes_total"`
	Written    uint64 `json:"disk_written_bytes_total"`

	Time      int64   `json:"unix"`
	Load      float64 `json:"load1"`
	CPU       float64 `json:"cpu_percent"`
	Available uint64  `json:"available_bytes"`
	SwapIn    uint64  `json:"swap_in_pages_total"`
	SwapOut   uint64  `json:"swap_out_pages_total"`
	RX        uint64  `json:"rx_bytes_total"`
	TX        uint64  `json:"tx_bytes_total"`
}

type ring struct {
	sync.Mutex
	previous, latest *networkPoint
	points           [360]point
	next, count      int
	total, idle      uint64
}

func (s *Service) sample() {
	f := strings.Fields(strings.SplitN(s.proc("stat"), "\n", 2)[0])
	load := strings.Fields(s.proc("loadavg"))
	if len(f) < 6 || len(load) == 0 {
		return
	}
	var total uint64
	for _, v := range f[1:min(9, len(f))] {
		total += parseUint(v)
	}
	idle := parseUint(f[4]) + parseUint(f[5])
	m := s.kvFile(s.BaseProc + "/meminfo")
	v := s.swapStats()
	p := point{Time: time.Now().Unix(), CPU: -1, Load: parseFloat(load[0]), Available: parseFirstUint(m["MemAvailable"]) * 1024}
	for _, line := range strings.Split(s.proc("diskstats"), "\n") {
		f := strings.Fields(line)
		if len(f) < 10 || !snapshot.BlockName(f[2]) || strings.HasPrefix(f[2], "dm-") || strings.HasPrefix(f[2], "md") {
			continue
		}
		p.Read += 512 * parseUint(f[5])
		p.Written += 512 * parseUint(f[9])
	}
	if n, ok := v["oom_kill"].(uint64); ok {
		p.OOMPlusOne = n + 1
	}
	p.SwapIn, _ = v["pswpin"].(uint64)
	p.SwapOut, _ = v["pswpout"].(uint64)
	dev := s.proc("net/dev")
	for _, line := range strings.Split(dev, "\n") {
		name, row, ok := strings.Cut(line, ":")
		cols := strings.Fields(row)
		if ok && strings.TrimSpace(name) != "lo" && len(cols) >= 9 {
			p.RX += parseUint(cols[0])
			p.TX += parseUint(cols[8])
		}
	}
	net := s.networkPoint(dev)
	r := s.history
	r.Lock()
	r.previous, r.latest = r.latest, net
	defer r.Unlock()
	if r.total > 0 && total > r.total && idle >= r.idle {
		p.CPU = 100 - pct(min(idle-r.idle, total-r.total), total-r.total)
	}
	r.total, r.idle = total, idle
	r.points[r.next] = p
	r.next = (r.next + 1) % len(r.points)
	r.count = min(r.count+1, len(r.points))
}

// EnableHistory must be called before serving requests.
func (s *Service) EnableHistory(ctx context.Context) {
	s.history = &ring{}
	s.sample()
	go func() {
		tick := time.NewTicker(10 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				s.sample()
			}
		}
	}()
}

func (s *Service) recent(_ context.Context, args result) (any, error) {
	r := s.history
	r.Lock()
	defer r.Unlock()
	n := min(max(1, getInt(args, "limit", 60)), r.count)
	data := make([]point, n)
	for i := range data {
		data[i] = r.points[(r.next-n+i+len(r.points))%len(r.points)]
	}
	summary := result{"interval_seconds": 10, "count": n, "samples": data}
	if n > 0 {
		peakCPU, peakLoad, minAvailable := -1.0, 0.0, data[0].Available
		for _, p := range data {
			peakCPU = max(peakCPU, p.CPU)
			peakLoad = max(peakLoad, p.Load)
			minAvailable = min(minAvailable, p.Available)
		}
		summary["peak_cpu_percent"] = peakCPU
		summary["peak_load1"] = peakLoad
		summary["min_available_bytes"] = minAvailable
	}
	return summary, nil
}
