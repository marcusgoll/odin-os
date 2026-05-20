package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"odin-os/internal/adapters/huginnbrowser"
)

func TestExtensionWSAuthRejectsMissingKey(t *testing.T) {
	t.Parallel()
	handler := newExtensionWSHandler("expected-key")
	srv := httptest.NewServer(handler)
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/extension"
	_, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	require.Error(t, err)
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

func TestExtensionWSRoundTrip(t *testing.T) {
	t.Parallel()
	pool := huginnbrowser.NewConnectionPool()
	handler := NewExtensionWSHandlerWithPool("expected-key", pool)
	srv := httptest.NewServer(handler)
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/extension"
	headers := http.Header{}
	headers.Set("X-Extension-Key", "expected-key")
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, headers)
	require.NoError(t, err)
	defer conn.Close()

	// Verify connection is registered
	require.Equal(t, 1, pool.Count())

	// Server sends a command; client echoes it back
	cmd := map[string]string{"action": "ping"}
	err = conn.WriteJSON(cmd)
	require.NoError(t, err)

	var resp map[string]string
	err = conn.ReadJSON(&resp)
	require.NoError(t, err)
	require.Equal(t, "pong", resp["action"])
}
