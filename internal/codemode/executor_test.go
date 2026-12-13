package codemode

import (
	"context"
	"encoding/json"
	"testing"
)

type fakeCaller map[string]func(context.Context, map[string]any) (any, error)

func (f fakeCaller) Call(ctx context.Context, name string, args map[string]any) (any, error) {
	fn, ok := f[name]
	if !ok {
		return nil, context.DeadlineExceeded
	}
	return fn(ctx, args)
}

func TestParseRejectsUnknownStepField(t *testing.T) {
	_, err := Parse([]byte(`{"steps":[{"call":"x","unexpected":true}]}`))
	if err == nil {
		t.Fatal("expected unknown field error")
	}
}

func TestExecutorCallsToolsAndReferencesOutputs(t *testing.T) {
	caller := fakeCaller{
		"procs": func(ctx context.Context, args map[string]any) (any, error) {
			return map[string]any{"procs": []any{
				map[string]any{"pid": 1, "name": "init", "cpu": 1},
				map[string]any{"pid": 22, "name": "nginx", "cpu": 90},
			}}, nil
		},
		"smart": func(ctx context.Context, args map[string]any) (any, error) {
			return map[string]any{"ok": true, "device": args["device"]}, nil
		},
	}
	raw := []byte(`{
		"version":1,
		"steps":[
			{"id":"list","call":"procs"},
			{"id":"hot","op":"filter","source":"#list.procs","where":{"cpu":">=50"}},
			{"id":"devices","op":"map","source":"#hot","fields":{"device":"item.name","pid":"item.pid"}},
			{"id":"smart","op":"foreach","source":"#devices","alias":"d","steps":[{"id":"s","call":"smart","args":{"device":"#d.device"}}],"output":"#s"}
		],
		"output":"#smart"
	}`)
	prog, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	out, err := New(caller, DefaultLimits()).Execute(context.Background(), *prog)
	if err != nil {
		t.Fatal(err)
	}
	bs, _ := json.Marshal(out)
	var res []map[string]any
	if err := json.Unmarshal(bs, &res); err != nil {
		t.Fatalf("decode output %#v: %v", out, err)
	}
	if len(res) != 1 {
		t.Fatalf("want 1 foreach output, got %s", bs)
	}
	if res[0]["device"] != "nginx" || res[0]["ok"] != true {
		t.Fatalf("unexpected result: %s", bs)
	}
}

func TestExecutorReduceAndObject(t *testing.T) {
	caller := fakeCaller{
		"thermal": func(ctx context.Context, args map[string]any) (any, error) {
			return map[string]any{"temps": []any{
				map[string]any{"name": "cpu", "celsius": 45},
				map[string]any{"name": "nvme", "celsius": 70},
			}}, nil
		},
	}
	out, err := New(caller, DefaultLimits()).Execute(context.Background(), Program{Steps: []Step{
		{ID: "t", Call: "thermal"},
		{ID: "hot", Op: "filter", Source: "#t.temps", Where: map[string]any{"celsius": ">=50"}},
		{ID: "summary", Op: "object", Fields: map[string]any{
			"max_temp": "$max(#t.temps.celsius)",
			"hot":      "#hot",
			"count":    "$count(#hot)",
		}},
	}, Output: "#summary"})
	if err != nil {
		t.Fatal(err)
	}
	bs, _ := json.Marshal(out)
	var got struct {
		MaxTemp float64          `json:"max_temp"`
		Hot     []map[string]any `json:"hot"`
		Count   int              `json:"count"`
	}
	if err := json.Unmarshal(bs, &got); err != nil {
		t.Fatal(err)
	}
	if got.MaxTemp != 70 || got.Count != 1 || len(got.Hot) != 1 || got.Hot[0]["name"] != "nvme" {
		t.Fatalf("unexpected output: %s", bs)
	}
}

func TestProgramFromArgsSupportsNestedProgram(t *testing.T) {
	args := map[string]any{
		"program": map[string]any{
			"version": 1,
			"steps": []any{
				map[string]any{"id": "x", "op": "object", "fields": map[string]any{"ok": "literal"}},
			},
		},
	}
	p, err := ProgramFromArgs(args)
	if err != nil {
		t.Fatal(err)
	}
	out, err := New(nil, DefaultLimits()).Execute(context.Background(), *p)
	if err != nil {
		t.Fatal(err)
	}
	m := out.(map[string]any)
	if m["ok"] != "literal" {
		t.Fatalf("unexpected %#v", out)
	}
}

func TestConditionSupportsMatchesAndRegex(t *testing.T) {
	if !conditionWithOp("nvme0n1", "matches", "^nvme[0-9]+n[0-9]+$") {
		t.Fatal("matches op failed")
	}
	if !conditionWithOp("nvme0n1", "regex", "^nvme[0-9]+n[0-9]+$") {
		t.Fatal("regex op failed")
	}
	if conditionWithOp("sda", "matches", "^nvme[0-9]+n[0-9]+$") {
		t.Fatal("matches op accepted non-matching value")
	}
	if !condition("nvme0n1", "matches:^nvme[0-9]+n[0-9]+$") {
		t.Fatal("matches prefix condition failed")
	}
}

func TestSharedProgramBudget(t *testing.T) {
	calls := 0
	e := New(fakeCaller{"metric": func(context.Context, map[string]any) (any, error) { calls++; return 1, nil }}, DefaultLimits())
	if _, err := e.Execute(context.Background(), Program{Steps: []Step{{Call: "code_mode"}}}); err == nil {
		t.Fatal("recursive call")
	}
	_, err := e.Execute(context.Background(), Program{Steps: []Step{{Op: "foreach", Max: 21, Source: make([]any, 21), Steps: []Step{{Call: "metric"}}}}})
	if err == nil || calls != 20 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
	steps := []Step{{ID: "base", Op: "object", Fields: map[string]any{"data": string(make([]byte, 1<<20))}}, {ID: "copies", Op: "object", Fields: map[string]any{"a": "#base", "b": "#base", "c": "#base", "d": "#base"}}}
	if _, err := e.Execute(context.Background(), Program{Steps: steps}); err == nil {
		t.Fatal("repeated references bypassed budget")
	}
}

func TestRejectAmbiguousProgram(t *testing.T) {
	valid := `{"steps":[{"id":"x","op":"object","fields":{"ok":"literal"}}]}`
	for _, args := range []map[string]any{
		{"program": valid, "steps": []any{}},
		{"program": valid + " {}"},
		{"program": `{"version":1,"version":1,"steps":[{"id":"x","op":"object","fields":{"ok":"literal"}}]}`},
	} {
		if _, err := ProgramFromArgs(args); err == nil {
			t.Fatal(args)
		}
	}
}
