package diag

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
)

type scenario struct {
	components, metrics []string
	pressure            string
}

var scenarios = map[string]scenario{
	"general_check":       {nil, []string{"get_load", "get_memory", "get_pressure"}, ""},
	"slow_server":         {nil, []string{"get_load", "get_pressure", "get_blocked_processes", "get_disk_latency"}, ""},
	"high_cpu":            {[]string{"pressure", "load"}, []string{"get_load", "get_cpu_throttling", "get_cpu_steal", "list_processes"}, "cpu"},
	"memory_pressure":     {[]string{"memory", "pressure", "oom"}, []string{"get_memory", "get_swap_stats", "get_oom_events"}, "memory"},
	"disk_full":           {[]string{"space", "inodes", "filesystems"}, []string{"get_disk_usage", "get_inode_exhaustion"}, ""},
	"disk_latency":        {[]string{"pressure", "raid", "smart"}, []string{"get_disk_latency", "get_disk_queue", "get_raid_rebuild", "get_blocked_processes"}, "io"},
	"network_degradation": {[]string{"conntrack"}, []string{"get_network_errors", "get_conntrack_usage", "get_network_summary", "get_network_saturation", "get_tcp_retransmissions", "get_socket_pressure"}, ""},
	"container_problems":  {[]string{"docker"}, []string{"get_container_health", "list_containers", "get_container_resources"}, ""},
	"hardware_health":     {[]string{"smart", "temperature", "raid"}, []string{"get_temperatures", "get_raid_status", "get_disk_smart"}, ""},
}

func (s *Service) Scenarios() []string {
	names := slices.Sorted(maps.Keys(scenarios))
	if s.LinuxOnly {
		names = slices.DeleteFunc(names, func(n string) bool { return n == "container_problems" })
	}
	return names
}

func (s *Service) healthSummary(ctx context.Context, args result) (any, error) {
	if len(args) == 0 {
		return s.health(ctx)
	}
	return s.report(ctx, args, false)
}

func (s *Service) diagnose(ctx context.Context, args result) (any, error) {
	return s.report(ctx, args, true)
}

var errReportArgs = errors.New("invalid diagnostic options")

func (s *Service) report(ctx context.Context, args result, diagnose bool) (any, error) {
	name, detail, limit, only := "general_check", "normal", 10, false
	for k, v := range args {
		switch k {
		case "scenario":
			if !diagnose {
				return nil, errReportArgs
			}
			name, _ = v.(string)
			if !slices.Contains(s.Scenarios(), name) {
				return nil, errReportArgs
			}
		case "detail":
			detail, _ = v.(string)
			if detail != "summary" && detail != "normal" && detail != "detailed" {
				return nil, errReportArgs
			}
		case "limit":
			switch n := v.(type) {
			case int:
				limit = n
			case float64:
				limit = int(n)
				if float64(limit) != n {
					return nil, errReportArgs
				}
			default:
				return nil, errReportArgs
			}
			if limit < 1 || limit > 50 {
				return nil, errReportArgs
			}
		case "only_problems":
			var ok bool
			only, ok = v.(bool)
			if !ok {
				return nil, errReportArgs
			}
		default:
			return nil, errReportArgs
		}
	}
	if s.Limits.MaxResultItems > 0 {
		limit = min(limit, s.Limits.MaxResultItems)
	}
	plan := scenarios[name]
	raw, err := s.healthFor(ctx, plan)
	if err != nil {
		return nil, err
	}
	out := raw.(result)
	issues := out["issues"].([]result)
	slices.SortStableFunc(issues, func(a, b result) int { return strings.Compare(a["severity"].(string), b["severity"].(string)) })
	out["issue_count"] = len(issues)
	if len(issues) > limit {
		out["issues"] = issues[:limit]
		out["truncated"] = true
	}
	if diagnose {
		out["scenario"] = name
	}
	checks := out["checks"].(map[string]string)
	var unknown []string
	for _, k := range slices.Sorted(maps.Keys(checks)) {
		if checks[k] == "unknown" {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		out["unknown_checks"] = unknown[:min(len(unknown), limit)]
		if len(unknown) > limit {
			out["truncated"] = true
		}
	}
	if detail == "summary" || only {
		delete(out, "checks")
		return out, nil
	}
	if detail == "normal" && !diagnose {
		return out, nil
	}
	evidence := result{}
	var missing []string
	for _, metric := range plan.metrics {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var params result
		if metric == "list_processes" {
			if detail != "detailed" {
				continue
			}
			params = result{"sort_by": "cpu", "order": "desc", "limit": limit}
		}
		val, err := s.dispatch(ctx, metric, params)
		if d, ok := val.(diskReport); ok {
			val = result{"disks": d.Disks, "age_seconds": d.Age}
		}
		row, ok := val.(result)
		if err != nil || !ok || len(row) == 0 {
			missing = append(missing, metric)
			continue
		}
		data := maps.Clone(row)
		delete(data, "raw")
		for key, v := range row {
			rv := reflect.ValueOf(v)
			if rv.Kind() != reflect.Slice {
				continue
			}
			data[key+"_count"] = rv.Len()
			if detail == "normal" {
				delete(data, key)
			} else if rv.Len() > limit {
				data[key] = rv.Slice(0, limit).Interface()
				out["truncated"] = true
			}
		}
		evidence[metric] = data
	}
	out["evidence"] = evidence
	if len(missing) > 0 {
		out["unavailable"] = missing
	}
	return out, ctx.Err()
}
