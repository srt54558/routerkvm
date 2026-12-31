package kvm

import (
	"strings"
	"testing"
)

func TestMCPMethodListingIncludesUpstreamParameterSyntax(t *testing.T) {
	got := mcpMethodList([]string{"setMode", "ping"}, func(n string) ([]string, []string) {
		if n == "setMode" {
			return []string{"width", "height"}, []string{"fps"}
		}
		return nil, nil
	})
	if len(got.Content) != 1 || got.Content[0].Text != "ping()\nsetMode(width, height, fps?)\n" {
		t.Fatalf("incorrect MCP method list: %v", got.Content)
	}
}
func TestMCPMethodResultPreservesStructuredOutput(t *testing.T) {
	r, e := mcpMethodResult(map[string]bool{"changed": false}, nil)
	if e != nil || r.Content[0].Text != `{"changed":false}` {
		t.Fatal(r, e)
	}
	r, e = mcpMethodResult(nil, &apiError{Message: "invalid input", Data: "field"})
	if r != nil || e == nil || !strings.Contains(e.Error(), "invalid input: field") {
		t.Fatal(r, e)
	}
}
