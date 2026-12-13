package codemode

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/ASlava12/diagnosis/internal/saferegex"
)

// ToolCaller is the read-only diagnostic tool dispatcher.
type ToolCaller interface {
	Call(ctx context.Context, name string, args map[string]any) (any, error)
}

// Executor runs a Program without exposing a general-purpose language.
type Executor struct {
	Caller ToolCaller
	Limits Limits
}

// New returns an executor bounded by the supplied limits.
func New(caller ToolCaller, limits Limits) *Executor {
	return &Executor{Caller: caller, Limits: limits.withDefaults()}
}

type evalState struct {
	caller     ToolCaller
	limits     Limits
	iterations int
	calls      int
	remaining  int
	exprDepth  int
}

type ctxData struct {
	outputs map[string]any
	vars    map[string]any
}

// Execute runs a parsed program.
func (e *Executor) Execute(ctx context.Context, program Program) (any, error) {
	limits := program.Limits.withDefaults()
	if e.Limits.MaxSteps > 0 && limits.MaxSteps > e.Limits.MaxSteps {
		limits.MaxSteps = e.Limits.MaxSteps
	}
	if e.Limits.MaxIterations > 0 && limits.MaxIterations > e.Limits.MaxIterations {
		limits.MaxIterations = e.Limits.MaxIterations
	}
	if e.Limits.MaxResultItems > 0 && limits.MaxResultItems > e.Limits.MaxResultItems {
		limits.MaxResultItems = e.Limits.MaxResultItems
	}
	if e.Limits.MaxDepth > 0 && limits.MaxDepth > e.Limits.MaxDepth {
		limits.MaxDepth = e.Limits.MaxDepth
	}
	state := &evalState{remaining: 4 << 20, caller: e.Caller, limits: limits}
	base := &ctxData{outputs: map[string]any{}, vars: map[string]any{}}
	var last any
	for i, step := range program.Steps {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if i >= limits.MaxSteps {
			return nil, fmt.Errorf("too many steps executed: %d", limits.MaxSteps)
		}
		if step.ID == "" {
			step.ID = fmt.Sprintf("step_%d", i)
		}
		out, err := state.runStep(ctx, base, step)
		if err != nil {
			return nil, fmt.Errorf("step %q: %w", step.ID, err)
		}
		base.outputs[step.ID] = out
		last = out
	}
	if program.Output != "" {
		out, err := state.evalExpr(program.Output, base)
		if err != nil {
			return nil, err
		}
		return state.cap(out), nil
	}
	return state.cap(last), nil
}

// Account references before copying or encoding a result. Stop walking as
// soon as the shared budget is exhausted, even for repeated subtrees.
func (s *evalState) charge(v any, depth int) error {
	s.remaining -= 16
	if depth > s.limits.MaxDepth || s.remaining < 0 {
		return fmt.Errorf("program result exceeds depth or size budget")
	}
	switch x := v.(type) {
	case string:
		s.remaining -= len(x)
	case map[string]any:
		for k, item := range x {
			s.remaining -= len(k)
			if err := s.charge(item, depth+1); err != nil {
				return err
			}
		}
	case []any:
		for _, item := range x {
			if err := s.charge(item, depth+1); err != nil {
				return err
			}
		}
	}
	if s.remaining < 0 {
		return fmt.Errorf("program result exceeds size budget")
	}
	return nil
}

func (s *evalState) runStep(ctx context.Context, parent *ctxData, step Step) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out, err := s.executeStep(ctx, parent, step)
	if err != nil {
		return nil, err
	}
	if err := s.charge(out, 0); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *evalState) executeStep(ctx context.Context, parent *ctxData, step Step) (any, error) {
	if step.Call != "" {
		if step.Call == "code_mode" {
			return nil, fmt.Errorf("nested code_mode is disabled")
		}
		s.calls++
		if s.calls > 20 {
			return nil, fmt.Errorf("too many diagnostic calls")
		}
		if s.caller == nil {
			return nil, fmt.Errorf("tool caller is not configured")
		}
		args, err := s.evalMap(step.Args, parent)
		if err != nil {
			return nil, err
		}
		if err := s.charge(args, 0); err != nil {
			return nil, err
		}
		raw, err := s.caller.Call(ctx, step.Call, args)
		if err != nil {
			return nil, err
		}
		normalized, err := normalizeJSON(raw)
		if err != nil {
			return nil, err
		}
		return s.cap(normalized), nil
	}

	src, err := s.evalValue(step.Source, parent)
	if err != nil {
		return nil, err
	}

	switch step.Op {
	case "filter":
		items := asSlice(src)
		out := make([]any, 0, len(items))
		for _, item := range items {
			if err := s.checkIteration(); err != nil {
				return nil, err
			}
			if matchesWhere(item, step.Where, s) {
				out = append(out, item)
			}
		}
		return out, nil
	case "map":
		items := asSlice(src)
		out := make([]any, 0, len(items))
		for _, item := range items {
			c := childData(parent, step.Alias, item)
			m, err := s.evalMap(step.Fields, c)
			if err != nil {
				return nil, err
			}
			if err := s.charge(m, 0); err != nil {
				return nil, err
			}
			out = append(out, m)
			if err := s.checkIteration(); err != nil {
				return nil, err
			}
		}
		return out, nil
	case "foreach":
		items := asSlice(src)
		max := step.Max
		if max <= 0 {
			max = 10
		}
		if max > s.limits.MaxIterations {
			max = s.limits.MaxIterations
		}
		if len(items) > max {
			items = items[:max]
		}
		alias := step.Alias
		if alias == "" {
			alias = "item"
		}
		out := make([]any, 0, len(items))
		for _, item := range items {
			child := childData(parent, alias, item)
			lastInner := any(nil)
			for i, inner := range step.Steps {
				if inner.ID == "" {
					inner.ID = fmt.Sprintf("%s_%d", step.ID, i)
				}
				innerOut, err := s.runStep(ctx, child, inner)
				if err != nil {
					return nil, err
				}
				child.outputs[inner.ID] = innerOut
				lastInner = innerOut
			}
			selected := lastInner
			if step.Output != "" {
				sel, err := s.evalExpr(step.Output, child)
				if err != nil {
					return nil, err
				}
				selected = sel
			}
			out = append(out, selected)
			if err := s.checkIteration(); err != nil {
				return nil, err
			}
		}
		return out, nil
	case "object", "merge":
		fields, err := s.evalMap(step.Fields, parent)
		if err != nil {
			return nil, err
		}
		if step.Op == "merge" {
			original, _ := src.(map[string]any)
			base := make(map[string]any, len(original)+len(fields))
			for k, v := range original {
				base[k] = v
			}
			for k, v := range fields {
				base[k] = v
			}
			return base, nil
		}
		return fields, nil
	case "take":
		items := asSlice(src)
		count := step.Count
		if count <= 0 {
			count = 10
		}
		if count > len(items) {
			count = len(items)
		}
		return items[:count], nil
	case "drop":
		items := asSlice(src)
		count := step.Drop
		if count < 0 {
			count = 0
		}
		if count > len(items) {
			count = len(items)
		}
		return items[count:], nil
	case "sort":
		items := asSlice(src)
		out := append([]any{}, items...)
		desc := strings.EqualFold(step.Order, "desc")
		sort.SliceStable(out, func(i, j int) bool {
			vi, _ := getPath(out[i], parsePath(step.By))
			vj, _ := getPath(out[j], parsePath(step.By))
			if desc {
				return compareOrdered(vi, vj) > 0
			}
			return compareOrdered(vi, vj) < 0
		})
		return out, nil
	case "unique":
		items := asSlice(src)
		seen := map[string]bool{}
		out := make([]any, 0, len(items))
		for _, item := range items {
			var v any = item
			if step.By != "" {
				v, _ = getPath(item, parsePath(step.By))
			}
			key := fmt.Sprintf("%v", v)
			if !seen[key] {
				seen[key] = true
				out = append(out, item)
			}
		}
		return out, nil
	case "keys":
		if m, ok := src.(map[string]any); ok {
			keys := make([]string, 0, len(m))
			for k := range m {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			return keys, nil
		}
		items := asSlice(src)
		idx := make([]string, 0, len(items))
		for i := range items {
			idx = append(idx, strconv.Itoa(i))
		}
		return idx, nil
	case "values":
		if m, ok := src.(map[string]any); ok {
			vals := make([]any, 0, len(m))
			for _, v := range m {
				vals = append(vals, v)
			}
			return vals, nil
		}
		return asSlice(src), nil
	case "count":
		if m, ok := src.(map[string]any); ok {
			return len(m), nil
		}
		return len(asSlice(src)), nil
	case "first":
		items := asSlice(src)
		if len(items) == 0 {
			return nil, nil
		}
		return items[0], nil
	case "last":
		items := asSlice(src)
		if len(items) == 0 {
			return nil, nil
		}
		return items[len(items)-1], nil
	case "sum", "min", "max", "reduce":
		items := asSlice(src)
		var nums []float64
		for _, item := range items {
			v := item
			if step.By != "" {
				v, _ = getPath(item, parsePath(step.By))
			} else if step.Expr != "" {
				vv, err := s.evalExpr(step.Expr, &ctxData{outputs: parent.outputs, vars: map[string]any{"item": item}})
				if err != nil {
					return nil, err
				}
				v = vv
			}
			collectFloats(v, &nums)
			if err := s.checkIteration(); err != nil {
				return nil, err
			}
		}
		op := step.Op
		if op == "reduce" {
			op = strings.ToLower(step.Reduce)
		}
		switch op {
		case "sum":
			sum := 0.0
			for _, n := range nums {
				sum += n
			}
			return sum, nil
		case "min":
			if len(nums) == 0 {
				return nil, nil
			}
			m := nums[0]
			for _, n := range nums[1:] {
				if n < m {
					m = n
				}
			}
			return m, nil
		case "max", "":
			if len(nums) == 0 {
				return nil, nil
			}
			m := nums[0]
			for _, n := range nums[1:] {
				if n > m {
					m = n
				}
			}
			return m, nil
		default:
			return nil, fmt.Errorf("unknown reduce operation %q", step.Reduce)
		}
	default:
		return nil, fmt.Errorf("unknown op %q", step.Op)
	}
}

func (s *evalState) checkIteration() error {
	s.iterations++
	if s.iterations > s.limits.MaxIterations {
		return fmt.Errorf("codemode exceeded %d iterations", s.limits.MaxIterations)
	}
	return nil
}

func childData(parent *ctxData, alias string, item any) *ctxData {
	outputs := make(map[string]any, len(parent.outputs))
	for k, v := range parent.outputs {
		outputs[k] = v
	}
	vars := make(map[string]any, len(parent.vars)+1)
	for k, v := range parent.vars {
		vars[k] = v
	}
	if alias == "" {
		alias = "item"
	}
	vars[alias] = item
	return &ctxData{outputs: outputs, vars: vars}
}

func (s *evalState) evalMap(m map[string]any, ctx *ctxData) (map[string]any, error) {
	if m == nil {
		return map[string]any{}, nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		ev, err := s.evalValue(v, ctx)
		if err != nil {
			return nil, err
		}
		out[k] = ev
	}
	return out, nil
}

func (s *evalState) evalValue(v any, ctx *ctxData) (any, error) {
	switch x := v.(type) {
	case string:
		return s.evalExpr(x, ctx)
	case map[string]any:
		return s.evalMap(x, ctx)
	case []any:
		out := make([]any, 0, len(x))
		for _, item := range x {
			if err := s.checkIteration(); err != nil {
				return nil, err
			}
			ev, err := s.evalValue(item, ctx)
			if err != nil {
				return nil, err
			}
			out = append(out, ev)
		}
		return out, nil
	default:
		return v, nil
	}
}

func (s *evalState) evalExpr(expr string, ctx *ctxData) (any, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return "", nil
	}
	if strings.HasPrefix(expr, "$") {
		if s.exprDepth >= s.limits.MaxDepth {
			return nil, fmt.Errorf("expression nesting too deep")
		}
		s.exprDepth++
		defer func() { s.exprDepth-- }()
		return s.evalFunc(expr, ctx)
	}
	if strings.HasPrefix(expr, "#") {
		id, path := parseRef(expr)
		v, ok := lookupRef(ctx, id)
		if !ok {
			return nil, fmt.Errorf("unknown reference %q", expr)
		}
		if len(path) > 0 {
			pv, ok := getPath(v, path)
			if !ok {
				return nil, fmt.Errorf("unresolved path %q", expr)
			}
			return pv, nil
		}
		return v, nil
	}
	if expr == "item" || strings.HasPrefix(expr, "item.") || strings.HasPrefix(expr, "item[") {
		v := ctx.vars["item"]
		path := parsePath(strings.TrimPrefix(strings.TrimPrefix(expr, "item"), "."))
		if len(path) == 0 {
			return v, nil
		}
		pv, ok := getPath(v, path)
		if !ok {
			return nil, fmt.Errorf("unresolved item path %q", expr)
		}
		return pv, nil
	}
	return expr, nil
}

func (s *evalState) evalFunc(expr string, ctx *ctxData) (any, error) {
	if !strings.Contains(expr, "(") || !strings.HasSuffix(expr, ")") {
		return nil, fmt.Errorf("invalid function expression %q", expr)
	}
	call, argExpr, _ := strings.Cut(expr, "(")
	argExpr = strings.TrimSuffix(argExpr, ")")
	name := strings.TrimPrefix(call, "$")
	var arg any
	if argExpr != "" {
		var err error
		arg, err = s.evalExpr(argExpr, ctx)
		if err != nil {
			return nil, err
		}
	}
	switch name {
	case "count":
		if m, ok := arg.(map[string]any); ok {
			return len(m), nil
		}
		return len(asSlice(arg)), nil
	case "keys":
		if m, ok := arg.(map[string]any); ok {
			keys := make([]string, 0, len(m))
			for k := range m {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			return keys, nil
		}
		return nil, fmt.Errorf("$keys expects an object")
	case "values":
		if m, ok := arg.(map[string]any); ok {
			vals := make([]any, 0, len(m))
			for _, v := range m {
				vals = append(vals, v)
			}
			return vals, nil
		}
		return asSlice(arg), nil
	case "first":
		items := asSlice(arg)
		if len(items) == 0 {
			return nil, nil
		}
		return items[0], nil
	case "last":
		items := asSlice(arg)
		if len(items) == 0 {
			return nil, nil
		}
		return items[len(items)-1], nil
	case "sum", "min", "max":
		var nums []float64
		collectFloats(arg, &nums)
		if len(nums) == 0 {
			return nil, nil
		}
		switch name {
		case "sum":
			s := 0.0
			for _, n := range nums {
				s += n
			}
			return s, nil
		case "min":
			m := nums[0]
			for _, n := range nums[1:] {
				if n < m {
					m = n
				}
			}
			return m, nil
		case "max":
			m := nums[0]
			for _, n := range nums[1:] {
				if n > m {
					m = n
				}
			}
			return m, nil
		}
	default:
		return nil, fmt.Errorf("unknown function %q", name)
	}
	return nil, fmt.Errorf("unknown function %q", name)
}

func lookupRef(ctx *ctxData, id string) (any, bool) {
	if id == "" {
		return nil, false
	}
	if v, ok := ctx.vars[id]; ok {
		return v, true
	}
	if v, ok := ctx.outputs[id]; ok {
		return v, true
	}
	return nil, false
}

func parseRef(s string) (string, []any) {
	s = strings.TrimPrefix(s, "#")
	end := len(s)
	for i, r := range s {
		if r == '.' || r == '[' {
			end = i
			break
		}
	}
	id := s[:end]
	return id, parsePath(s[end:])
}

func parsePath(s string) []any {
	s = strings.TrimSpace(s)
	if s == "" || s == "." {
		return nil
	}
	s = strings.TrimPrefix(s, ".")
	var out []any
	i := 0
	for i < len(s) {
		if s[i] == '[' {
			j := strings.IndexByte(s[i:], ']')
			if j < 0 {
				break
			}
			idxStr := s[i+1 : i+j]
			if n, err := strconv.Atoi(idxStr); err == nil {
				out = append(out, n)
			} else {
				out = append(out, strings.Trim(idxStr, "\"'"))
			}
			i += j + 1
			if i < len(s) && s[i] == '.' {
				i++
			}
			continue
		}
		j := strings.IndexAny(s[i:], ".[")
		var seg string
		if j < 0 {
			seg = s[i:]
			i = len(s)
		} else {
			seg = s[i : i+j]
			i += j
			if i < len(s) && s[i] == '.' {
				i++
			}
		}
		if seg != "" {
			out = append(out, seg)
		}
	}
	return out
}

func getPath(v any, path []any) (any, bool) {
	cur := v
	for _, p := range path {
		switch key := p.(type) {
		case int:
			items := asSlice(cur)
			if key < 0 || key >= len(items) {
				return nil, false
			}
			cur = items[key]
		case string:
			if m, ok := cur.(map[string]any); ok {
				next, ok := m[key]
				if !ok {
					return nil, false
				}
				cur = next
				continue
			}
			items := asSlice(cur)
			if idx, err := strconv.Atoi(key); err == nil && idx >= 0 && idx < len(items) {
				cur = items[idx]
				continue
			}
			if len(items) == 0 {
				return nil, false
			}
			mapped := make([]any, 0, len(items))
			allOK := true
			for _, item := range items {
				next, ok := getPath(item, []any{key})
				if !ok {
					allOK = false
					break
				}
				mapped = append(mapped, next)
			}
			if !allOK {
				return nil, false
			}
			cur = mapped
		default:
			return nil, false
		}
	}
	return cur, true
}

func asSlice(v any) []any {
	switch x := v.(type) {
	case nil:
		return nil
	case []any:
		return x
	case []string:
		out := make([]any, 0, len(x))
		for _, s := range x {
			out = append(out, s)
		}
		return out
	case []map[string]any:
		out := make([]any, 0, len(x))
		for _, m := range x {
			out = append(out, m)
		}
		return out
	default:
		if isStringSlice(v) {
			b, err := json.Marshal(v)
			if err == nil {
				var out []any
				if json.Unmarshal(b, &out) == nil {
					return out
				}
			}
		}
		return nil
	}
}

func isStringSlice(v any) bool {
	_, ok := v.([]string)
	return ok
}

func collectFloats(v any, out *[]float64) {
	switch x := v.(type) {
	case nil:
		return
	case []any:
		for _, item := range x {
			collectFloats(item, out)
		}
	case map[string]any:
		for _, item := range x {
			collectFloats(item, out)
		}
	default:
		if f, ok := toFloat(x); ok {
			*out = append(*out, f)
		}
	}
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	default:
		return 0, false
	}
}

func compareOrdered(a, b any) int {
	af, aok := toFloat(a)
	bf, bok := toFloat(b)
	if aok && bok {
		switch {
		case af < bf:
			return -1
		case af > bf:
			return 1
		default:
			return 0
		}
	}
	as := fmt.Sprintf("%v", a)
	bs := fmt.Sprintf("%v", b)
	return strings.Compare(as, bs)
}

func matchesWhere(item any, where map[string]any, s *evalState) bool {
	for field, cond := range where {
		got, ok := getPath(item, parsePath(field))
		if !ok {
			return false
		}
		if !condition(got, cond) {
			return false
		}
	}
	return true
}

func condition(got, want any) bool {
	if c, ok := want.(map[string]any); ok {
		if opVal, exists := c["op"]; exists {
			return conditionWithOp(got, stringAny(opVal), c["value"])
		}
	}
	if str, ok := want.(string); ok {
		str = strings.TrimSpace(str)
		for _, op := range []string{">=", "<=", "==", "!=", ">", "<"} {
			if strings.HasPrefix(str, op) {
				return conditionWithOp(got, op, parseMaybeScalar(strings.TrimSpace(strings.TrimPrefix(str, op))))
			}
		}
		for _, op := range []string{"contains:", "matches:"} {
			if strings.HasPrefix(strings.ToLower(str), op) {
				return conditionWithOp(got, strings.TrimSuffix(op, ":"), strings.TrimSpace(str[len(op):]))
			}
		}
		if strings.Contains(str, " ") {
			parts := strings.SplitN(str, " ", 2)
			if parts[1] == "=" || parts[1] == "==" {
				return conditionWithOp(got, "==", parts[2])
			}
		}
	}
	return conditionWithOp(got, "==", want)
}

func conditionWithOp(got any, op string, want any) bool {
	op = strings.ToLower(strings.TrimSpace(op))
	switch op {
	case "", "=", "==", "equals":
		return equalScalar(got, want)
	case "!=", "not":
		return !equalScalar(got, want)
	case ">":
		return compareOrdered(got, want) > 0
	case ">=":
		return compareOrdered(got, want) >= 0
	case "<":
		return compareOrdered(got, want) < 0
	case "<=":
		return compareOrdered(got, want) <= 0
	case "contains":
		return strings.Contains(strings.ToLower(fmt.Sprintf("%v", got)), strings.ToLower(fmt.Sprintf("%v", want)))
	case "matches", "regex":
		ok, err := saferegex.Match(stringAny(want), stringAny(got))
		return err == nil && ok
	case "exists":
		return got != nil
	case "empty", "missing":
		return strings.TrimSpace(stringAny(got)) == ""
	default:
		return false
	}
}

func equalScalar(a, b any) bool {
	if af, aok := toFloat(a); aok {
		if bf, bok := toFloat(b); bok {
			return af == bf
		}
	}
	if ab, ok := a.(bool); ok {
		if bb, ok2 := b.(bool); ok2 {
			return ab == bb
		}
	}
	return strings.EqualFold(stringAny(a), stringAny(b))
}

func parseMaybeScalar(s string) any {
	s = strings.TrimSpace(s)
	if s == "true" {
		return true
	}
	if s == "false" {
		return false
	}
	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		return i
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return f
	}
	return s
}

func stringAny(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

func normalizeJSON(v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *evalState) cap(v any) any {
	return capValue(v, s.limits.MaxResultItems, 0)
}

func capValue(v any, maxItems, depth int) any {
	if maxItems <= 0 {
		maxItems = 1000
	}
	if depth > 50 {
		return map[string]any{"_truncated": true}
	}
	switch x := v.(type) {
	case string:
		if len(x) > 1_000_000 {
			return x[:1_000_000] + "...(truncated)"
		}
		return x
	case []any:
		limit := minInt(len(x), maxItems)
		out := make([]any, 0, limit+1)
		for i := 0; i < limit; i++ {
			out = append(out, capValue(x[i], maxItems, depth+1))
		}
		if len(x) > limit {
			out = append(out, map[string]any{"_truncated_items": len(x) - limit})
		}
		return out
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		limit := minInt(len(keys), maxItems)
		out := make(map[string]any, limit+1)
		for _, k := range keys[:limit] {
			out[k] = capValue(x[k], maxItems, depth+1)
		}
		if len(keys) > limit {
			out["_truncated_keys"] = len(keys) - limit
		}
		return out
	default:
		return v
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
