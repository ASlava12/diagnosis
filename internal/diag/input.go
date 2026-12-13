package diag

import (
	"encoding/json"
	"errors"

	"github.com/google/jsonschema-go/jsonschema"
)

// Inputs are built once from fixed definitions. Untrusted tool names never
// allocate cache entries. Unlisted diagnostics have a closed empty schema.
type inputSpec struct {
	raw       result
	validator *jsonschema.Resolved
}

func compileInput(raw result) inputSpec {
	b, err := json.Marshal(raw)
	if err != nil {
		panic(err)
	}
	var schema jsonschema.Schema
	if err = json.Unmarshal(b, &schema); err != nil {
		panic(err)
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		panic(err)
	}
	return inputSpec{raw, resolved}
}

var emptyInput = compileInput(emptyObject())
var toolInputs = makeInputs()
var linuxDiagnosis = compileInput(reportSchema((&Service{LinuxOnly: true}).Scenarios()))

func reportSchema(scenarios []string) result {
	props := result{
		"detail":        result{"type": "string", "enum": []string{"summary", "normal", "detailed"}, "default": "normal"},
		"only_problems": result{"type": "boolean", "description": "Show findings and unknown checks without healthy checks or extra metrics."},
		"limit":         result{"type": "integer", "minimum": 1, "maximum": 50, "default": 10, "description": "Maximum issues and rows per evidence table."},
	}
	if scenarios != nil {
		props["scenario"] = result{"type": "string", "enum": scenarios, "default": "general_check"}
	}
	return objectSchema(props)
}

func makeInputs() map[string]inputSpec {
	specs := map[string]inputSpec{
		"get_health_summary":      compileInput(reportSchema(nil)),
		"diagnose_host":           compileInput(reportSchema((&Service{}).Scenarios())),
		"get_container_processes": compileInput(objectSchema(result{"pid": intProp("Optional PID in the visible process namespace.")})),
		"list_processes":          compileInput(listProcessesSchema()),
		"get_sysctl":              compileInput(sysctlSchema()),
		"get_disk_smart":          compileInput(objectSchema(result{"device": stringProp("Optional exact disk name such as /dev/nvme0n1. Omit to list all cached disks.")})),
		"get_metrics":             compileInput(objectSchema(result{"name": stringProp("Metric name from discover_metrics."), "args": result{"type": "object", "additionalProperties": true}}, "name")),
		"get_metrics_history":     compileInput(objectSchema(result{"limit": intProp("Recent 10-second samples, up to 360. Default 60.")})),
		"code_mode":               compileInput(codeModeSchema()),
	}
	for _, name := range []string{"get_service_resources", "get_service_status", "get_service_restarts", "list_failed_services"} {
		specs[name] = compileInput(objectSchema(result{"name": stringProp("Optional exact service name including .service for systemd.")}))
	}
	for _, name := range []string{"get_disk_usage", "get_disk_inodes"} {
		specs[name] = compileInput(diskUsageSchema())
	}
	return specs
}

func (s *Service) input(name string) inputSpec {
	if s.LinuxOnly && name == "diagnose_host" {
		return linuxDiagnosis
	}
	if spec, ok := toolInputs[name]; ok {
		return spec
	}
	return emptyInput
}

// InputSchema returns the read-only schema used by discovery and execution.
func (s *Service) InputSchema(name string) map[string]any { return s.input(name).raw }

func (s *Service) validateInput(name string, args result) error {
	if len(args) == 0 && name != "get_metrics" {
		return nil
	}
	if s.input(name).validator.Validate(args) != nil {
		return errors.New("invalid diagnostic arguments")
	}
	return nil
}

func emptyObject() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false}
}

func objectSchema(properties map[string]any, required ...string) map[string]any {
	if required == nil {
		required = []string{}
	}
	return map[string]any{
		"type":                 "object",
		"properties":           properties,
		"required":             required,
		"additionalProperties": false,
	}
}

func listProcessesSchema() map[string]any {
	return objectSchema(map[string]any{
		"limit":     intProp("Maximum number of processes to return. Default 100."),
		"sort_by":   stringProp("Sort by pid, name, comm, state, user, mem, rss_kb, cpu_percent, time/cpu/utime/stime, threads, etime/age/start."),
		"order":     stringProp("asc or desc. Default asc."),
		"sample_ms": intProp("CPU sampling window in milliseconds. Default 250."),
		"where":     map[string]any{"type": "object", "description": "Filter map. Values may be exact, or a condition string like \">=5\", \"<10\", \"contains:nginx\", \"matches:^sshd$\", \"not:0\", or an object like {\"op\":\"contains\",\"value\":\"nginx\"}.", "additionalProperties": true},
	})
}

func sysctlSchema() map[string]any {
	return objectSchema(map[string]any{
		"name":    stringProp("Dotted sysctl name, e.g. vm.swappiness."),
		"filter":  stringProp("Regex filter for sysctl names."),
		"pattern": stringProp("Alias for filter."),
		"limit":   intProp("Maximum sysctl entries to return. Defaults to all allowed names."),
	})
}

func diskUsageSchema() map[string]any {
	return objectSchema(map[string]any{"mount": stringProp("Optional local mount point, e.g. / or /var.")})
}

func codeModeSchema() map[string]any {
	return objectSchema(map[string]any{
		"version": map[string]any{"type": "integer", "description": "Program format version. Omit or use 1."},
		"limits":  codeModeLimitsSchema(),
		"steps":   map[string]any{"type": "array", "description": "Ordered safe diagnostic steps.", "items": map[string]any{"type": "object", "additionalProperties": true}},
		"output":  stringProp("Optional expression selecting final output, e.g. #summary."),
		"program": map[string]any{"description": "Full program object or JSON string. Use this field alone."},
	})
}

func codeModeLimitsSchema() map[string]any {
	return objectSchema(map[string]any{
		"max_steps":        intProp("Maximum number of steps."),
		"max_iterations":   intProp("Maximum loop/map iterations."),
		"max_result_items": intProp("Maximum items in returned arrays/maps."),
		"max_depth":        intProp("Maximum result nesting depth."),
	})
}

func stringProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func intProp(desc string) map[string]any {
	return map[string]any{"type": "integer", "minimum": 0, "description": desc}
}
