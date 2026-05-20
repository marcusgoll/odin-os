package huginnbrowser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newMockWebSocketPair(t *testing.T) (serverConn, clientConn *websocket.Conn) {
	t.Helper()
	upgrader := websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool { return true },
	}
	serverCh := make(chan *websocket.Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Logf("upgrade error: %v", err)
			return
		}
		serverCh <- ws
	}))
	defer srv.Close()

	wsURL := strings.Replace(srv.URL, "http://", "ws://", 1)
	clientConn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	require.NoError(t, err)

	serverConn = <-serverCh
	t.Cleanup(func() {
		serverConn.Close()
		clientConn.Close()
	})
	return serverConn, clientConn
}

func TestExtensionDriverRunSendsRequestAndReturnsResponse(t *testing.T) {
	t.Parallel()
	pool := NewConnectionPool()

	// Mock a connected extension
	serverConn, clientConn := newMockWebSocketPair(t)
	pool.Register("test-conn", serverConn)

	driver := NewExtensionDriver(pool, "test-conn")
	req := Request{Objective: "scrape page", StartURLs: []string{"https://example.com"}, AllowedDomains: []string{"example.com"}, MaxPages: 1, MaxDurationSeconds: 30}

	// Run in goroutine because driver blocks waiting for response
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		// Simulate extension reading request and sending response
		var received Request
		err := clientConn.ReadJSON(&received)
		assert.NoError(t, err)
		assert.Equal(t, "scrape page", received.Objective)

		resp := Response{Status: "success", AdapterKind: "extension"}
		err = clientConn.WriteJSON(resp)
		assert.NoError(t, err)
	}()

	resp, err := driver.Run(ctx, req)
	require.NoError(t, err)
	require.Equal(t, "success", resp.Status)
	require.Equal(t, "extension", resp.AdapterKind)

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for mock extension goroutine")
	}
}

func TestExtensionDriverRunReturnsErrorWhenOffline(t *testing.T) {
	t.Parallel()
	pool := NewConnectionPool()
	driver := NewExtensionDriver(pool, "missing-conn")

	ctx := context.Background()
	_, err := driver.Run(ctx, Request{Objective: "test", StartURLs: []string{"https://example.com"}, AllowedDomains: []string{"example.com"}, MaxPages: 1, MaxDurationSeconds: 30})
	require.Error(t, err)
	require.Contains(t, err.Error(), "local_browser_offline")
}

func TestExtensionDriverRunRespectsShortDeadline(t *testing.T) {
	t.Parallel()
	pool := NewConnectionPool()

	serverConn, clientConn := newMockWebSocketPair(t)
	pool.Register("test-conn", serverConn)

	driver := NewExtensionDriver(pool, "test-conn")
	req := Request{Objective: "scrape page", StartURLs: []string{"https://example.com"}, AllowedDomains: []string{"example.com"}, MaxPages: 1, MaxDurationSeconds: 30}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	_, err := driver.Run(ctx, req)
	require.Error(t, err)

	// Drain the client side so the mock websocket goroutine can exit cleanly.
	go func() {
		var received Request
		_ = clientConn.ReadJSON(&received)
		_ = clientConn.WriteJSON(Response{Status: "success"})
	}()
}
