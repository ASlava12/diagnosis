package diag

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ASlava12/diagnosis/internal/saferegex"
)

func (s *Service) readTrim(path string) string {
	if s == nil || s.FS == nil {
		return ""
	}
	b, err := s.FS.ReadFileLimited(filepath.Clean(path), 1<<20)
	if err != nil {
		return ""
	}
	return strings.TrimRight(strings.ToValidUTF8(string(b), "\ufffd"), "\n\x00")
}

func (s *Service) readFileBounded(path string, limit int64) ([]byte, error) {
	if limit <= 0 {
		limit = s.Limits.MaxOutputBytes
	}
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%q is a directory", path)
	}
	size := info.Size()
	if size > limit {
		size = limit
	}
	b := make([]byte, size)
	n, err := f.Read(b)
	if err != nil && !errors.Is(err, os.ErrClosed) && n == 0 {
		return nil, err
	}
	return b[:n], nil
}

func parseUint(s string) uint64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0
	}
	return v
}

func parseInt(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0
	}
	return v
}

func parseFloat(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return v
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case string:
		return parseFloat(x), x != ""
	default:
		return 0, false
	}
}

func stringAny(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case nil:
		return ""
	default:
		return strings.TrimSpace(fmt.Sprint(x))
	}
}

func matchesFilter(item map[string]any, where map[string]any) bool {
	if len(where) == 0 {
		return true
	}
	for field, cond := range where {
		got, ok := lookupFilterPath(item, field)
		if !ok {
			if conditionAllowsMissing(cond) {
				continue
			}
			return false
		}
		if !conditionMatch(got, cond) {
			return false
		}
	}
	return true
}

func lookupFilterPath(item map[string]any, path string) (any, bool) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, false
	}
	if v, ok := item[path]; ok {
		return v, true
	}
	if !strings.Contains(path, ".") {
		return nil, false
	}
	parts := strings.Split(path, ".")
	if len(parts) == 0 {
		return nil, false
	}
	cur := any(item)
	for _, seg := range parts {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		v, exists := m[seg]
		if !exists {
			return nil, false
		}
		cur = v
	}
	return cur, true
}

func conditionAllowsMissing(cond any) bool {
	if c, ok := cond.(map[string]any); ok {
		op := strings.ToLower(strings.TrimSpace(stringAny(c["op"])))
		switch op {
		case "", "not", "!=", "ne", "empty", "missing":
			return op == "not" || op == "!=" || op == "ne" || op == "empty" || op == "missing"
		}
	}
	return false
}

func conditionMatch(got any, want any) bool {
	if c, ok := want.(map[string]any); ok {
		if opVal, exists := c["op"]; exists {
			return conditionWithOp(got, stringAny(opVal), c["value"])
		}
		if eqVal, exists := c["equals"]; exists {
			return conditionWithOp(got, "==", eqVal)
		}
		if v, exists := c["value"]; exists && len(c) == 1 {
			return conditionWithOp(got, "==", v)
		}
	}
	if str, ok := want.(string); ok {
		s := strings.TrimSpace(str)
		for _, op := range []string{">=", "<=", "==", "!=", ">", "<"} {
			if strings.HasPrefix(s, op) {
				rest := strings.TrimSpace(strings.TrimPrefix(s, op))
				return conditionWithOp(got, op, parseMaybeScalar(rest))
			}
		}
		lower := strings.ToLower(s)
		for _, prefix := range []string{"contains:", "matches:", "regex:", "not:", "ne:"} {
			if strings.HasPrefix(lower, prefix) {
				op := strings.TrimSuffix(prefix, ":")
				if op == "regex" {
					op = "matches"
				}
				if op == "ne" {
					op = "!="
				}
				return conditionWithOp(got, op, strings.TrimSpace(s[len(prefix):]))
			}
		}
		if strings.Contains(s, " ") {
			parts := strings.SplitN(s, " ", 2)
			switch parts[1] {
			case "=", "==", "equals", "!=", ">", "<", ">=", "<=", "contains", "matches":
				if len(parts) > 2 {
					return conditionWithOp(got, parts[1], parts[2])
				}
			}
		}
	}
	return conditionWithOp(got, "==", want)
}

func conditionWithOp(got any, op string, want any) bool {
	op = strings.ToLower(strings.TrimSpace(op))
	switch op {
	case "", "=", "==", "equals", "eq":
		return equalAny(got, want)
	case "!=", "ne", "not":
		return !equalAny(got, want)
	case ">", "gt":
		return compareOrdered(got, want) > 0
	case ">=", "ge":
		return compareOrdered(got, want) >= 0
	case "<", "lt":
		return compareOrdered(got, want) < 0
	case "<=", "le":
		return compareOrdered(got, want) <= 0
	case "contains":
		return strings.Contains(strings.ToLower(stringAny(got)), strings.ToLower(stringAny(want)))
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
	return strings.Compare(stringAny(a), stringAny(b))
}

func parseMaybeScalar(s string) any {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "true":
		return true
	case "false":
		return false
	case "null", "nil":
		return nil
	}
	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		return i
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return f
	}
	return s
}

func equalAny(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	if af, ok1 := toFloat(a); ok1 {
		if bf, ok2 := toFloat(b); ok2 {
			return af == bf
		}
	}
	if ab, ok1 := a.(bool); ok1 {
		if bb, ok2 := b.(bool); ok2 {
			return ab == bb
		}
		if sb, ok2 := b.(string); ok2 {
			return strings.EqualFold(sb, strconv.FormatBool(ab))
		}
	}
	return strings.EqualFold(stringAny(a), stringAny(b))
}

func mapAny(v any) (map[string]any, bool) {
	if m, ok := v.(map[string]any); ok {
		return m, true
	}
	if bs, ok := v.([]byte); ok {
		var m map[string]any
		if err := json.Unmarshal(bs, &m); err == nil {
			return m, true
		}
	}
	if str, ok := v.(string); ok {
		var m map[string]any
		if err := json.Unmarshal([]byte(str), &m); err == nil {
			return m, true
		}
	}
	return nil, false
}

func sliceAny(v any) []any {
	switch x := v.(type) {
	case []any:
		return x
	case []map[string]any:
		out := make([]any, 0, len(x))
		for _, i := range x {
			out = append(out, i)
		}
		return out
	case []string:
		out := make([]any, 0, len(x))
		for _, i := range x {
			out = append(out, i)
		}
		return out
	default:
		return nil
	}
}

func normalizeArgs(args map[string]any) map[string]any {
	if args == nil {
		return map[string]any{}
	}
	if raw, ok := args["args"]; ok {
		if m, ok := mapAny(raw); ok {
			out := make(map[string]any, len(m)+len(args)-1)
			for k, v := range args {
				if k != "args" {
					out[k] = v
				}
			}
			for k, v := range m {
				out[k] = v
			}
			return out
		}
	}
	return args
}

func truncateBytes(b []byte, limit int64) []byte {
	if limit <= 0 || int64(len(b)) <= limit {
		return b
	}
	return append(append([]byte(nil), b[:limit]...), []byte("\n...(truncated)")...)
}

func truncateString(s string, limit int) string {
	if limit <= 0 || len(s) <= limit {
		return s
	}
	return s[:limit] + "...(truncated)"
}

func ctxSleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

var deviceRE = regexp.MustCompile(`^/dev/(nvme\d+n?\d*|sd[a-z]+|hd[a-z]|vd[a-z]+|xvd[a-z]+|ada\d+|mmcblk\d+)$`)

func validateDeviceArg(device string) (string, error) {
	device = filepath.Clean(strings.TrimSpace(device))
	if device == "" {
		return "", errors.New("device is required")
	}
	if !deviceRE.MatchString(device) {
		return "", fmt.Errorf("unexpected device name %q", device)
	}
	return device, nil
}
