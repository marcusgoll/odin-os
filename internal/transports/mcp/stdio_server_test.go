package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestStdioServerInitialize(t *testing.T) {
	t.Parallel()
	srv := NewStdioServer("fake-api-key", "http://localhost:8080")
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}` + "\n")
	out := &strings.Builder{}

	err := srv.RunOnce(in, out)
	require.NoError(t, err)

	var resp map[string]interface{}
	err = json.Unmarshal([]byte(strings.TrimSpace(out.String())), &resp)
	require.NoError(t, err)
	require.Equal(t, float64(1), resp["id"])
	require.NotNil(t, resp["result"])
}

func TestStdioServerListTools(t *testing.T) {
	t.Parallel()
	srv := NewStdioServer("fake-api-key", "http://localhost:8080")
	in := strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}` + "\n")
	out := &strings.Builder{}

	err := srv.RunOnce(in, out)
	require.NoError(t, err)

	var resp map[string]interface{}
	err = json.Unmarshal([]byte(strings.TrimSpace(out.String())), &resp)
	require.NoError(t, err)

	result := resp["result"].(map[string]interface{})
	tools := result["tools"].([]interface{})
	require.GreaterOrEqual(t, len(tools), 7)
}
