package c2mcp

import (
	"reflect"
	"testing"

	"github.com/Autumn-27/artex/modules/execution/mcp_bridge"
)

func TestToolsAndRegister(t *testing.T) {
	tools := Tools()
	if len(tools) != 3 {
		t.Fatalf("expected 3 C2 tools, got %d", len(tools))
	}
	names := map[string]bool{}
	for _, tool := range tools {
		if names[tool.Name] {
			t.Fatalf("duplicate tool name %q", tool.Name)
		}
		names[tool.Name] = true
		if tool.Category != "c2" || tool.Risk == "" || tool.Command.Executable == "" || tool.TargetParam == "" {
			t.Fatalf("incomplete C2 tool descriptor: %+v", tool)
		}
		if _, ok := tool.InputSchema.Properties[tool.TargetParam]; !ok {
			t.Fatalf("tool %q has target param missing from schema", tool.Name)
		}
	}
	for _, want := range []string{"c2.listener.create", "c2.task", "c2.payload.build"} {
		if !names[want] {
			t.Fatalf("missing tool %q", want)
		}
	}
	reg := mcpbridge.NewRegistry("qisha-c2-test")
	if err := Register(reg); err != nil {
		t.Fatalf("register: %v", err)
	}
	for _, want := range []string{"c2.listener.create", "c2.task", "c2.payload.build"} {
		if _, ok := reg.Get(want); !ok {
			t.Fatalf("registered tool %q missing", want)
		}
	}
	if err := Register(reg); err == nil {
		t.Fatal("duplicate registration should fail")
	}
	if err := Register(nil); err == nil {
		t.Fatal("nil registry should fail")
	}
}

func TestParseOptions(t *testing.T) {
	got := ParseOptions([]string{"a=1", " b = two ", "=bad", "novalue", "", "c=x=y"})
	want := map[string]string{"a": "1", "b": "two", "c": "x=y"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseOptions = %#v, want %#v", got, want)
	}
}
