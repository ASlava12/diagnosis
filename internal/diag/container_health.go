package diag

import (
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/ASlava12/diagnosis/internal/snapshot"
)

// Only two bounded counter sets are retained, independent of the history
// ring. Re-reading a snapshot at the same timestamp preserves the interval.
type counterSet struct {
	at     time.Time
	values map[string]uint64
}
type deltas struct {
	sync.Mutex
	previous, latest counterSet
}

func (d *deltas) update(now time.Time, values map[string]uint64) (counterSet, float64) {
	d.Lock()
	defer d.Unlock()
	if now.After(d.latest.at) {
		d.previous, d.latest = d.latest, counterSet{now, values}
	}
	if !now.Equal(d.latest.at) || d.previous.at.IsZero() {
		return counterSet{}, 0
	}
	dt := now.Sub(d.previous.at).Seconds()
	if dt <= 0 || dt > 300 {
		return counterSet{}, 0
	}
	return d.previous, dt
}

func (s *Service) containerHealth(st snapshot.Status, groups groupScan) result {
	byID := map[string]result{}
	restarts := map[string]uint64{}
	for _, c := range st.Containers {
		restarts[c.ID] = uint64(c.Restarts)
	}
	var last counterSet
	var seconds float64
	if s.runtimeState != nil && len(restarts) > 0 {
		last, seconds = s.runtimeState.restarts.update(st.Time, restarts)
	}
	for _, c := range st.Containers {
		row := result{"id": c.ID, "runtime": "docker", "state": c.State, "oom_killed": c.OOM, "restarts": c.Restarts}
		if c.Health != "" {
			row["health"] = c.Health
		}
		if prev, ok := last.values[c.ID]; ok && restarts[c.ID] >= prev {
			n := restarts[c.ID] - prev
			row["restart_delta"] = n
			row["restart_window_seconds"] = seconds
			row["restarts_per_minute"] = float64(n) * 60 / seconds
			row["possible_restart_loop"] = n >= 3
		}
		byID[c.ID] = row
	}
	for _, g := range groups.Rows {
		id := g["id"].(string)
		row := byID[id]
		if row == nil {
			row = result{"id": id, "runtime": g["runtime"]}
			byID[id] = row
		}
		for _, k := range []string{"unlimited", "oom_kill", "oom_kill_delta", "oom_window_seconds", "user_slice"} {
			if v, ok := g[k]; ok {
				row[k] = v
			}
		}
	}
	rows := make([]result, 0, len(byID))
	problems := 0
	for _, id := range slices.Sorted(maps.Keys(byID)) {
		row := byID[id]
		delta, _ := row["oom_kill_delta"].(uint64)
		if row["state"] == "restarting" || row["state"] == "dead" || row["health"] == "unhealthy" || row["oom_killed"] == true || row["possible_restart_loop"] == true || delta > 0 {
			row["problem"] = true
			problems++
		}
		rows = append(rows, row)
	}
	slices.SortStableFunc(rows, func(a, b result) int {
		if a["problem"] == b["problem"] {
			return 0
		}
		if a["problem"] == true {
			return -1
		}
		return 1
	})
	return result{"containers": rows, "problem_count": problems, "truncated": groups.Truncated || st.Truncated}
}

func (s *Service) sampleGroups() groupScan {
	scan := s.dockerGroups()
	values := map[string]uint64{}
	for _, r := range scan.Rows {
		if n, ok := r["oom_kill"].(uint64); ok {
			values[r["id"].(string)] = n
		}
	}
	last, seconds := s.runtimeState.oom.update(time.Now(), values)
	for _, r := range scan.Rows {
		id := r["id"].(string)
		n, ok := values[id]
		if old, found := last.values[id]; ok && found && n >= old {
			r["oom_kill_delta"] = n - old
			r["oom_window_seconds"] = seconds
		}
	}
	return scan
}
