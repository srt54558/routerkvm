package kvm

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// The appliance and OpenWrt use the same public MCP method signatures and
// JSON result envelope. Each supplies its own authorized method table.
func mcpMethodList(names []string, signature func(string) ([]string, []string)) *mcpResult {
	sort.Strings(names)
	var out strings.Builder
	for _, name := range names {
		required, optional := signature(name)
		params := append([]string(nil), required...)
		for _, k := range optional {
			params = append(params, k+"?")
		}
		fmt.Fprintf(&out, "%s(%s)\n", name, strings.Join(params, ", "))
	}
	return mcpText(out.String())
}

func mcpMethodResult(result any, apiErr *apiError) (*mcpResult, error) {
	if apiErr != nil {
		if apiErr.Data != "" {
			return nil, fmt.Errorf("%s: %s", apiErr.Message, apiErr.Data)
		}
		return nil, apiErr
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	return mcpText(string(encoded)), nil
}
