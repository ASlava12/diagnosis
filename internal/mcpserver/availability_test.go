package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/ASlava12/diagnosis/internal/diag"
	"github.com/ASlava12/diagnosis/internal/snapshot"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestAvailabilityWhileConnected(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	dir := t.TempDir()
	file := filepath.Join(dir, "smart.json")
	svc := &diag.Service{FS: diag.NewSafeFS(dir), SnapshotFile: file, UtilityRoot: dir}
	srv := NewServer(Options{Name: "test", Version: "test", Diag: svc})
	c, s := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, s, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	cs, err := client.Connect(ctx, c, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	exe := filepath.Join(dir, snapshot.VMStat)
	if err := os.MkdirAll(filepath.Dir(exe), 0755); err != nil {
		t.Fatal(err)
	}
	const name = "get_vm_activity"
	check := func(want bool) {
		t.Helper()
		list, err := cs.ListTools(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		has := slices.ContainsFunc(list.Tools, func(tool *mcp.Tool) bool { return tool.Name == name })
		if has != want || slices.Contains(svc.Tools(), name) != want {
			t.Fatalf("expected visibility %v got %v", want, has)
		}
		for _, call := range []*mcp.CallToolParams{{Name: name, Arguments: map[string]any{}}, {Name: "code_mode", Arguments: map[string]any{"steps": []any{map[string]any{"call": name}}}}} {
			result, err := cs.CallTool(ctx, call)
			if ok := err == nil && !result.IsError; ok != want {
				t.Fatalf("%s success=%v want %v err=%v", call.Name, ok, want, err)
			}
		}
	}
	write := func(at time.Time) {
		b, err := json.Marshal(snapshot.Snapshot{Version: 1, CollectedAt: at, Metrics: snapshot.Metrics{VM: &snapshot.VMActivity{Runnable: 1}}})
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(file, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	check(false)
	write(time.Now())
	check(false)
	if err = os.WriteFile(exe, []byte("fixture only"), 0755); err != nil {
		t.Fatal(err)
	}
	check(true)
	if err = os.Remove(exe); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Call(ctx, name, nil); err == nil {
		t.Fatal("direct request accepted after removal")
	}
	check(false)
	if err = os.WriteFile(exe, nil, 0755); err != nil {
		t.Fatal(err)
	}
	check(true)
	write(time.Now().Add(-time.Hour))
	check(false)
	if err = os.WriteFile(file, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	check(false)
}
