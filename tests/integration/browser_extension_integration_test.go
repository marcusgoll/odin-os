package integration_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"odin-os/internal/adapters/huginnbrowser"
	"odin-os/internal/executors/browser"
	"odin-os/internal/store/sqlite"
)

func openBrowserTestStore(t *testing.T) *sqlite.Store {
	t.Helper()
	store := openTempStore(t)
	store.Now = func() time.Time {
		return time.Date(2026, 5, 5, 12, 0, 0, 0, time.UTC)
	}
	return store
}

func TestBrowserExtensionLocalTaskFlow(t *testing.T) {
	t.Parallel()
	store := openBrowserTestStore(t)
	defer store.Close()
	pool := huginnbrowser.NewConnectionPool()

	// Mock extension connection
	srv, clientConn := newWSTestServer(t, pool)
	defer srv.Close()
	defer clientConn.Close()

	driver := huginnbrowser.NewExtensionDriver(pool, "test-conn")
	remoteAdapter := &huginnbrowser.StubAdapter{}

	svc := &browser.Service{
		Store:        store,
		Adapter:      remoteAdapter,
		LocalAdapter: driver,
	}

	// Simulate extension echo
	go func() {
		for {
			var req huginnbrowser.Request
			if err := clientConn.ReadJSON(&req); err != nil {
				return
			}
			resp := huginnbrowser.Response{Status: "success", VisitedURLs: req.StartURLs}
			if err := clientConn.WriteJSON(resp); err != nil {
				return
			}
		}
	}()

	ctx := context.Background()
	goal, err := store.CreateGoal(ctx, sqlite.CreateGoalParams{Title: "Test local browser"})
	require.NoError(t, err)

	result, err := svc.Run(ctx, browser.ReadOnlyTask{
		GoalID:             goal.ID,
		Target:             "local",
		StartURLs:          []string{"https://example.com"},
		AllowedDomains:     []string{"example.com"},
		Objective:          "test scrape",
		MaxPages:           1,
		MaxDurationSeconds: 30,
	})
	require.NoError(t, err)
	require.Equal(t, "recorded", result.Status)
	require.Equal(t, "success", result.AdapterStatus)
	require.NotZero(t, result.EvidenceID)
}

func TestBrowserExtensionRemoteTaskFlow(t *testing.T) {
	t.Parallel()
	store := openBrowserTestStore(t)
	defer store.Close()

	svc := &browser.Service{
		Store:   store,
		Adapter: &huginnbrowser.StubAdapter{},
	}

	ctx := context.Background()
	goal, err := store.CreateGoal(ctx, sqlite.CreateGoalParams{Title: "Test remote browser"})
	require.NoError(t, err)

	result, err := svc.Run(ctx, browser.ReadOnlyTask{
		GoalID:             goal.ID,
		Target:             "remote",
		StartURLs:          []string{"https://example.com"},
		AllowedDomains:     []string{"example.com"},
		Objective:          "test scrape",
		MaxPages:           1,
		MaxDurationSeconds: 30,
	})
	require.NoError(t, err)
	require.Equal(t, "recorded", result.Status)
	require.NotZero(t, result.EvidenceID)
}

func TestBrowserExtensionOfflineFailsFast(t *testing.T) {
	t.Parallel()
	store := openBrowserTestStore(t)
	defer store.Close()
	pool := huginnbrowser.NewConnectionPool() // empty
	driver := huginnbrowser.NewExtensionDriver(pool, "missing")

	svc := &browser.Service{
		Store:        store,
		Adapter:      &huginnbrowser.StubAdapter{},
		LocalAdapter: driver,
	}

	ctx := context.Background()
	goal, err := store.CreateGoal(ctx, sqlite.CreateGoalParams{Title: "Test offline"})
	require.NoError(t, err)

	_, err = svc.Run(ctx, browser.ReadOnlyTask{
		GoalID:             goal.ID,
		Target:             "local",
		StartURLs:          []string{"https://example.com"},
		AllowedDomains:     []string{"example.com"},
		Objective:          "test scrape",
		MaxPages:           1,
		MaxDurationSeconds: 30,
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "local_browser_offline")
}

func newWSTestServer(t *testing.T, pool *huginnbrowser.ConnectionPool) (*httptest.Server, *websocket.Conn) {
	t.Helper()
	upgrader := websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool { return true },
	}
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		require.NoError(t, err)
		pool.Register("test-conn", conn)
		<-done
	}))

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/extension"
	headers := http.Header{}
	headers.Set("X-Extension-Key", "test-key")
	clientConn, _, err := websocket.DefaultDialer.Dial(wsURL, headers)
	require.NoError(t, err)

	// Wait for registration
	time.Sleep(100 * time.Millisecond)

	t.Cleanup(func() {
		close(done)
		if clientConn != nil {
			clientConn.Close()
		}
		srv.Close()
	})

	return srv, clientConn
}
