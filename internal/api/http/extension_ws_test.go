package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"odin-os/internal/adapters/huginnbrowser"
	httpapi "odin-os/internal/api/http"
)

func TestExtensionWSAuthRejectsMissingKey(t *testing.T) {
	t.Parallel()
	pool := huginnbrowser.NewConnectionPool()
	handler := httpapi.NewExtensionWSHandlerWithPool("expected-key", pool)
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
	handler := httpapi.NewExtensionWSHandlerWithPool("expected-key", pool)
	srv := httptest.NewServer(handler)
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/extension"
	headers := http.Header{}
	headers.Set("X-Extension-Key", "expected-key")
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, headers)
	require.NoError(t, err)
	defer conn.Close()

	// Verify connection is registered (retry to avoid race with server registration)
	var count int
	for i := 0; i < 10; i++ {
		count = pool.Count()
		if count == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	require.Equal(t, 1, count)

	// Server sends a command; client echoes it back
	cmd := map[string]string{"action": "ping"}
	err = conn.WriteJSON(cmd)
	require.NoError(t, err)

	var resp map[string]string
	err = conn.ReadJSON(&resp)
	require.NoError(t, err)
	require.Equal(t, "pong", resp["action"])
}
