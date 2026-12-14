package diag

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
)

func (s *Service) metrics() []string {
	all := make(map[string]handler)
	for name := range coreTools {
		all[name] = nil
	}
	if s.history != nil {
		all["get_metrics_history"] = s.recent
	}
	maps.Copy(all, s.optionalTools())
	maps.Copy(all, s.linuxTools(""))
	maps.Copy(all, s.platformTools())
	maps.Copy(all, s.advanced(""))
	maps.Copy(all, s.infrastructure(""))
	return slices.Sorted(maps.Keys(all))
}

func (s *Service) Tools() []string {
	if !s.Compact {
		return s.metrics()
	}
	names := []string{"code_mode", "discover_metrics", "get_health_summary", "get_metrics"}
	if s.history != nil {
		names = append(names, "get_metrics_history")
	}
	return names
}

func (s *Service) Call(ctx context.Context, name string, args result) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.runtimeState != nil {
		s.runtimeState.active.Add(1)
		defer s.runtimeState.active.Add(-1)
	}
	if s.Compact {
		if name == "discover_metrics" || name == "get_metrics" {
			if err := s.validateInput(name, args); err != nil {
				return nil, err
			}
		}
		switch name {
		case "discover_metrics":
			names := s.metrics()
			names = slices.DeleteFunc(names, func(n string) bool { return n == "list_tools" || n == "code_mode" })
			return result{"metrics": names}, nil
		case "get_metrics":
			metric, _ := args["name"].(string)
			if metric == "code_mode" || metric == "list_tools" {
				return nil, errors.New("use a diagnostic metric")
			}
			params, ok := args["args"].(result)
			if !ok && args["args"] != nil {
				return nil, errors.New("args must be an object")
			}
			return s.dispatch(ctx, metric, params)
		case "code_mode", "get_health_summary", "get_metrics_history":
		default:
			return nil, fmt.Errorf("unknown tool %q", name)
		}
	}
	return s.dispatch(ctx, name, args)
}

func (s *Service) dispatch(ctx context.Context, name string, args result) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := s.validateInput(name, args); err != nil {
		return nil, err
	}
	if d := ttl[name]; d > 0 && len(args) == 0 && s.runtimeState != nil {
		return s.runtimeState.fetch(ctx, name, d, func() (any, error) { return s.invoke(ctx, name, nil) })
	}
	return s.invoke(ctx, name, args)
}

func (s *Service) invoke(ctx context.Context, name string, args result) (any, error) {
	if fn := coreTools[name]; fn != nil {
		return fn(s, ctx, args)
	}
	if name == "get_metrics_history" && s.history != nil {
		return s.recent(ctx, args)
	}
	fn := s.advanced(name)[name]
	if fn == nil {
		fn = s.infrastructure(name)[name]
	}
	if fn == nil {
		fn = s.optionalTools()[name]
	}
	if fn == nil {
		fn = s.platformTools()[name]
	}
	if fn == nil {
		fn = s.linuxTools(name)[name]
	}
	if fn == nil {
		return nil, fmt.Errorf("unknown metric %q", name)
	}
	return fn(ctx, args)
}

// The DSL reaches the same bounded diagnostics in both presentation modes.
type metricCaller struct{ s *Service }

func (c metricCaller) Call(ctx context.Context, name string, args result) (any, error) {
	if name == "code_mode" || name == "list_tools" {
		return nil, errors.New("expected a diagnostic metric")
	}
	return c.s.dispatch(ctx, name, args)
}
