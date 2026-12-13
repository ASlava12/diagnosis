package mcpserver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ASlava12/diagnosis/internal/codemode"
	"github.com/ASlava12/diagnosis/internal/diag"
)

func TestServerExposesReadOnlyToolsAndCodeMode(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	proc := filepath.Join(root, "proc")
	sys := filepath.Join(root, "sys")
	etc := filepath.Join(root, "etc")
	if err := os.MkdirAll(proc, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sys, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(etc, 0755); err != nil {
		t.Fatal(err)
	}
	svc := &diag.Service{
		FS:       diag.NewSafeFS(proc, sys, etc),
		BaseProc: proc,
		BaseSys:  sys,
		BaseEtc:  etc,
		Limits:   diag.Limits{MaxResultItems: 100, MaxOutputBytes: 1 << 20, MaxSteps: 10, MaxIterations: 100, MaxDepth: 10},
	}
	srv := NewServer(Options{Name: "agent-diagnostic-test", Version: "test", Diag: svc, CodeModeLimits: codemode.DefaultLimits()})

	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := srv.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = serverSession.Close() }()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = clientSession.Close() }()

	tools, err := clientSession.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, tool := range tools.Tools {
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint || tool.Description == "" {
			t.Fatal(tool.Name)
		}
		found[tool.Name] = true
	}
	for _, want := range []string{"list_processes", "get_sysctl", "get_disk_usage", "get_temperatures", "get_system_info", "get_cpu_info", "list_disks", "list_filesystems", "code_mode"} {
		if !found[want] {
			t.Fatalf("tool %q not exposed: %v", want, found)
		}
	}

	for _, name := range []string{"read_proc", "list_proc", "read_sys", "list_sys", "get_dns", "get_disk_smart", "get_hardware_sensors", "get_disk_io", "get_cpu_usage", "get_numa_stats", "get_vm_activity", "get_disk_geometry", "get_cpu_topology"} {
		if found[name] {
			t.Fatal(name)
		}
		if _, err := svc.Call(ctx, name, nil); err == nil {
			t.Fatal(name)
		}
	}
	res, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "code_mode",
		Arguments: map[string]any{
			"program": map[string]any{
				"version": 1,
				"steps": []any{
					map[string]any{
						"id":     "summary",
						"op":     "object",
						"fields": map[string]any{"ok": "literal", "read_only": "true"},
					},
				},
				"output": "#summary",
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("code_mode returned error: %#v", res)
	}
	m, ok := res.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("structured content not a map: %#v", res.StructuredContent)
	}
	if m["ok"] != "literal" || m["read_only"] != "true" {
		t.Fatalf("unexpected structured content: %#v", m)
	}
}

func TestToolErrorsStayPrivate(t *testing.T) {
	const private = "PRIVATE_VALUE"
	for _, tc := range []struct {
		args string
		out  any
		err  error
	}{
		{`{"PRIVATE_VALUE":}`, nil, nil},
		{`["PRIVATE_VALUE"]`, nil, nil},
		{`{}`, nil, &os.PathError{Op: "open", Path: "/etc/" + private, Err: os.ErrPermission}},
		{`{}`, nil, errors.New(private)},
		{`{}`, func() {}, nil},
	} {
		fn := toolHandler(1000, func(context.Context, map[string]any) (any, error) { return tc.out, tc.err })
		res, err := fn(context.Background(), &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Arguments: []byte(tc.args)}})
		if err != nil || !res.IsError || res.StructuredContent != nil || strings.Contains(res.Content[0].(*mcp.TextContent).Text, private) {
			t.Fatal("unsafe error response")
		}
	}
}

func TestMalformedArgumentsNeverDispatched(t *testing.T) {
	handler := toolHandler(1024, func(context.Context, map[string]any) (any, error) {
		t.Fatal("dispatched malformed input")
		return nil, nil
	})
	for _, raw := range []string{"null", "[]", `{"name":"first","name":"second"}`, `{"args":{"name":"first","name":"second"}}`, `{}{}`} {
		res, err := handler(context.Background(), &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Arguments: []byte(raw)}})
		if err != nil || !res.IsError {
			t.Errorf("accepted %s", raw)
		}
	}
}
