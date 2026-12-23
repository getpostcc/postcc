package handlers

import (
	"net/http"
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"
)

// Customers' assistants read everything the publish-mode MCP server says, so
// its text names PostCC and never the upstream project. Machine identifiers
// such as ui://widget/openpost-scheduler-v1.html keep the upstream spelling.
func TestMCPPublishModeNamesPostCCOnly(t *testing.T) {
	t.Parallel()
	srv := newMCPPublishTestServer(t)
	upstream := regexp.MustCompile(`OpenPost|openpo\.st`)
	calls := []struct {
		method string
		params map[string]any
	}{
		{"initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "test", "version": "1"}}},
		{"tools/list", map[string]any{}},
		{"prompts/list", map[string]any{}},
		{"prompts/get", map[string]any{"name": "plan_social_post", "arguments": map[string]any{"idea": "A launch video"}}},
		{"resources/list", map[string]any{}},
		{"resources/read", map[string]any{"uri": mcpAppWidgetURI}},
		{"resources/read", map[string]any{"uri": mcpUploadWidgetURI}},
	}
	for _, call := range calls {
		resp := srv.request(t, "web-token", map[string]any{"jsonrpc": "2.0", "id": call.method, "method": call.method, "params": call.params})
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		body := resp.Body.String()
		require.NotContains(t, body, `"error"`, call.method)
		require.Contains(t, body, "PostCC", call.method)
		for _, match := range upstream.FindAllStringIndex(body, -1) {
			t.Errorf("%s says %q", call.method, body[max(0, match[0]-60):min(len(body), match[1]+60)])
		}
	}
}
