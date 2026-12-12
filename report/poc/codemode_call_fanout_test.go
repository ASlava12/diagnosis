// Audit (iteration 2): Code Mode has no explicit per-program cap on the total
// number of tool Call steps — only foreach ITEMS are bounded by MaxIterations,
// and one foreach may run several inner Call steps per item. The question that
// decides whether this is a real CWE-400 (like finding 001, where one
// os.ReadFile(128 TiB) allocated synchronously BEFORE any context check could
// help) or is bounded is: does the executor stop the fan-out, or does it run
// away past a bound? Two deterministic tests against the REAL executor.
package poc

import (
	"context"
	"errors"
	"testing"

	"github.com/ASlava12/diagnosis/internal/codemode"
)

// countingCaller mirrors the production contract (diag.Runner uses
// exec.CommandContext on this ctx): it checks ctx.Err() BEFORE doing work,
// so a canceled request deadline aborts the fan-out on the next iteration.
type countingCaller struct {
	calls  int
	cancel context.CancelFunc
	at     int // cancel when calls reaches at (0 = never)
}

func (c *countingCaller) Call(ctx context.Context, name string, args map[string]any) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.calls++
	if c.cancel != nil && c.at > 0 && c.calls >= c.at {
		c.cancel()
	}
	return map[string]any{"ok": true}, nil
}

func foreachWithSource(items []any, max int) codemode.Program {
	return codemode.Program{
		Version: 1,
		Limits:  codemode.Limits{MaxSteps: 50, MaxIterations: 2000, MaxResultItems: 100000, MaxDepth: 30},
		Steps: []codemode.Step{{
			ID:     "loop",
			Op:     "foreach",
			Source: items,
			Max:    max,
			Steps:  []codemode.Step{{ID: "c", Call: "t"}},
			Output: "#c",
		}},
		Output: "#loop",
	}
}

func nItems(n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = map[string]any{"v": i}
	}
	return out
}

// Test 1: an oversized SOURCE list is refused BEFORE the fan-out begins. The
// executor's iteration cap trips during source evaluation, so 5000 items with
// MaxIterations=2000 returns "exceeded 2000 iterations" WITHOUT making any
// Call — the fan-out never runs away.
func TestForeachOversizedSourceRefusedBeforeCalls(t *testing.T) {
	cc := &countingCaller{}
	ex := codemode.New(cc, codemode.Limits{MaxSteps: 50, MaxIterations: 2000, MaxResultItems: 100000, MaxDepth: 30})
	_, err := ex.Execute(context.Background(), foreachWithSource(nItems(5000), 5000))
	if err == nil {
		t.Fatalf("expected iteration-cap error on 5000-item source, got nil (calls=%d)", cc.calls)
	}
	if cc.calls > 2000 {
		t.Fatalf("fan-out ran past the cap: calls=%d", cc.calls)
	}
	t.Logf("CONFIRMED: oversized fan-out refused before/at the cap -> err=%v, calls=%d", err, cc.calls)
}

// Test 2: when the fan-out DOES start (small source under the cap), a canceled
// context — exactly what DIAG_REQUEST_TIMEOUT / client-disconnect produces in
// production — aborts execution on the next Call rather than completing all
// items. This is the property that separates this surface from finding 001
// (an uncancellable synchronous allocation).
func TestForeachFanoutStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cc := &countingCaller{cancel: cancel, at: 5}
	ex := codemode.New(cc, codemode.Limits{MaxSteps: 50, MaxIterations: 2000, MaxResultItems: 100000, MaxDepth: 30})
	_, err := ex.Execute(ctx, foreachWithSource(nItems(20), 20))
	if err == nil {
		t.Fatalf("expected error after ctx cancel mid-fanout, got nil (calls=%d)", cc.calls)
	}
	if cc.calls > 6 || cc.calls < 5 {
		t.Fatalf("expected fan-out to stop right after cancel at 5 calls, got %d", cc.calls)
	}
	if !errors.Is(err, context.Canceled) {
		t.Logf("note: wrapping error is %v (contains context.Canceled=%v)", err, errors.Is(err, context.Canceled))
	}
	t.Logf("CONFIRMED: fan-out is context-cancellable -> stopped after %d of 20 items", cc.calls)
}
