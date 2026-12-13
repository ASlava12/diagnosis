// Package codemode implements a minimal safe Code Mode DSL.
package codemode

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/ASlava12/diagnosis/internal/limitjson"
)

// Program is a small safe diagnostic pipeline expressed as JSON.
type Program struct {
	Version int    `json:"version,omitempty"`
	Limits  Limits `json:"limits,omitempty"`
	Steps   []Step `json:"steps"`
	Output  string `json:"output,omitempty"`
}

// Limits bounds program execution.
type Limits struct {
	MaxSteps       int `json:"max_steps,omitempty"`
	MaxIterations  int `json:"max_iterations,omitempty"`
	MaxResultItems int `json:"max_result_items,omitempty"`
	MaxDepth       int `json:"max_depth,omitempty"`
}

// Step is one DSL operation or tool call.
type Step struct {
	ID     string         `json:"id,omitempty"`
	Call   string         `json:"call,omitempty"`
	Args   map[string]any `json:"args,omitempty"`
	Op     string         `json:"op,omitempty"`
	Source any            `json:"source,omitempty"`
	Where  map[string]any `json:"where,omitempty"`
	Fields map[string]any `json:"fields,omitempty"`
	Alias  string         `json:"alias,omitempty"`
	Max    int            `json:"max,omitempty"`
	Steps  []Step         `json:"steps,omitempty"`
	Output string         `json:"output,omitempty"`
	Count  int            `json:"count,omitempty"`
	Drop   int            `json:"drop,omitempty"`
	By     string         `json:"by,omitempty"`
	Order  string         `json:"order,omitempty"`
	Expr   string         `json:"expr,omitempty"`
	Reduce string         `json:"reduce,omitempty"`
}

// ProgramFromArgs converts a tool call's arguments into a parsed Program.
// The program may arrive either as args["program"] (object or JSON string)
// or as the whole args object.
func ProgramFromArgs(args map[string]any) (*Program, error) {
	raw, err := programArgsBytes(args)
	if err != nil {
		return nil, err
	}
	return Parse(raw)
}

func programArgsBytes(args map[string]any) ([]byte, error) {
	if args == nil {
		return nil, errors.New("code_mode program is required")
	}
	if v, ok := args["program"]; ok {
		if len(args) != 1 {
			return nil, errors.New("use either program or inline steps")
		}
		switch x := v.(type) {
		case string:
			return []byte(x), nil
		case json.RawMessage:
			return x, nil
		case []byte:
			return x, nil
		default:
			return json.Marshal(x)
		}
	}
	return json.Marshal(args)
}

// Default limits for production.
func DefaultLimits() Limits {
	return Limits{MaxSteps: 20, MaxIterations: 200, MaxResultItems: 200, MaxDepth: 10}
}

func (l Limits) withDefaults() Limits {
	if l.MaxSteps <= 0 {
		l.MaxSteps = DefaultLimits().MaxSteps
	}
	if l.MaxIterations <= 0 {
		l.MaxIterations = DefaultLimits().MaxIterations
	}
	if l.MaxResultItems <= 0 {
		l.MaxResultItems = DefaultLimits().MaxResultItems
	}
	if l.MaxDepth <= 0 {
		l.MaxDepth = DefaultLimits().MaxDepth
	}
	return l
}

// Parse parses JSON program and rejects unknown fields.
func Parse(raw []byte) (*Program, error) {
	if err := limitjson.Validate(raw, 30, 200000); err != nil {
		return nil, fmt.Errorf("invalid code_mode program json: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var p Program
	if err := dec.Decode(&p); err != nil {
		return nil, err
	}
	if p.Version != 0 && p.Version != 1 {
		return nil, fmt.Errorf("unsupported codemode version %d", p.Version)
	}
	if len(p.Steps) == 0 {
		return nil, errors.New("program has no steps")
	}
	p.Limits = p.Limits.withDefaults()
	if err := validateSteps(p.Steps, p.Limits, 0); err != nil {
		return nil, err
	}
	return &p, nil
}

func validateSteps(steps []Step, limits Limits, depth int) error {
	if depth > 3 {
		return errors.New("codemode nested steps too deep")
	}
	if len(steps) == 0 {
		return errors.New("empty step list")
	}
	if len(steps) > limits.MaxSteps {
		return fmt.Errorf("too many steps: %d > %d", len(steps), limits.MaxSteps)
	}
	ids := map[string]bool{}
	for i, s := range steps {
		id := s.ID
		if id == "" {
			id = fmt.Sprintf("step_%d", i)
		}
		if !validName(id) {
			return fmt.Errorf("invalid id %q", id)
		}
		if ids[id] {
			return fmt.Errorf("duplicate id %q", id)
		}
		ids[id] = true
		has := 0
		if s.Call != "" {
			has++
		}
		if s.Op != "" {
			has++
		}
		if has != 1 {
			return fmt.Errorf("step %q must have exactly one of call or op", id)
		}
		if s.Op != "" && !isKnownOp(s.Op) {
			return fmt.Errorf("unknown op %q", s.Op)
		}
		if len(s.Steps) > 0 {
			if s.Op != "foreach" {
				return fmt.Errorf("nested steps are only allowed in foreach")
			}
			if err := validateSteps(s.Steps, limits, depth+1); err != nil {
				return err
			}
		}
		if err := validateExpressionArgs(s.Args, 0); err != nil {
			return err
		}
		if err := validateExpressionMap(s.Fields, 0); err != nil {
			return err
		}
	}
	return nil
}

func isKnownOp(op string) bool {
	switch op {
	case "filter", "map", "foreach", "object", "take", "drop", "sort", "unique", "reduce", "merge", "keys", "values", "count", "first", "last", "sum", "min", "max":
		return true
	default:
		return false
	}
}

func validName(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !(r == '_' || r == '-' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) {
			return false
		}
	}
	return true
}

func validateExpressionArgs(m map[string]any, depth int) error {
	if depth > 8 {
		return errors.New("args too deep")
	}
	for _, v := range m {
		if err := validateExprValue(v, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func validateExprValue(v any, depth int) error {
	if depth > 8 {
		return errors.New("args too deep")
	}
	switch x := v.(type) {
	case map[string]any:
		return validateExpressionArgs(x, depth)
	case []any:
		for _, y := range x {
			if err := validateExprValue(y, depth+1); err != nil {
				return err
			}
		}
	case string:
		if strings.HasPrefix(x, "#") || strings.HasPrefix(x, "$") || strings.HasPrefix(x, "item") {
			if len(x) > 1024 {
				return errors.New("expression too long")
			}
		}
	}
	return nil
}

func validateExpressionMap(m map[string]any, depth int) error {
	if depth > 4 {
		return errors.New("fields too deep")
	}
	for k := range m {
		if !validName(strings.ReplaceAll(k, ".", "_")) {
			return fmt.Errorf("invalid field name %q", k)
		}
	}
	return validateExpressionArgs(m, depth)
}
