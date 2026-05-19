package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"odin-os/internal/runtime/snapshots"
	"odin-os/internal/store/sqlite"
)

func openSnapshotHTTPStore(t *testing.T) *sqlite.Store {
	t.Helper()
	ctx := context.Background()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "odin.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	return store
}

func seedWorkspaceForHTTP(t *testing.T, ctx context.Context, store *sqlite.Store) sqlite.Workspace {
	t.Helper()
	ws, err := store.CreateWorkspace(ctx, sqlite.CreateWorkspaceParams{
		Key:  fmt.Sprintf("ws-%d", time.Now().UnixNano()),
		Name: "Test Workspace",
	})
	if err != nil {
		t.Fatalf("CreateWorkspace() error = %v", err)
	}
	return ws
}

func TestSnapshotHandlerCreate(t *testing.T) {
	store := openSnapshotHTTPStore(t)
	ws := seedWorkspaceForHTTP(t, context.Background(), store)
	deps := Dependencies{Store: store}
	server := httptest.NewServer(NewOperationalHandler(deps))
	defer server.Close()

	body, _ := json.Marshal(map[string]any{
		"object_type":  "work_item",
		"object_id":    42,
		"object_key":   "task-42",
		"summary":      "Test snapshot",
		"kind":         "manual",
		"workspace_id": ws.ID,
		"scope":        "workspace",
		"scope_key":    ws.Key,
	})
	resp, err := http.Post(server.URL+"/api/snapshots", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("POST error: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusCreated)
	}
	var snapshot sqlite.Snapshot
	if err := json.NewDecoder(resp.Body).Decode(&snapshot); err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if snapshot.ObjectID != 42 {
		t.Fatalf("object_id = %d, want 42", snapshot.ObjectID)
	}
}

func TestSnapshotHandlerShow(t *testing.T) {
	ctx := context.Background()
	store := openSnapshotHTTPStore(t)
	ws := seedWorkspaceForHTTP(t, ctx, store)
	recorder := snapshots.Recorder{Store: store}
	snap, err := recorder.Record(ctx, snapshots.CreateParams{
		WorkspaceID: ws.ID,
		Scope:       "workspace",
		ScopeKey:    ws.Key,
		ObjectType:  "work_item",
		ObjectID:    1,
		ObjectKey:   "task-1",
		Kind:        "manual",
		TriggeredBy: "operator",
		Summary:     "Show test",
		StateJSON:   `{"status":"running"}`,
	})
	if err != nil {
		t.Fatalf("Record() error = %v", err)
	}

	deps := Dependencies{Store: store}
	server := httptest.NewServer(NewOperationalHandler(deps))
	defer server.Close()

	resp, err := http.Get(server.URL + "/api/snapshots/" + snap.SnapshotKey)
	if err != nil {
		t.Fatalf("GET error: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
	var view snapshots.SnapshotView
	if err := json.NewDecoder(resp.Body).Decode(&view); err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if view.Snapshot.ID != snap.ID {
		t.Fatalf("snapshot ID = %d, want %d", view.Snapshot.ID, snap.ID)
	}
}

func TestSnapshotHandlerList(t *testing.T) {
	ctx := context.Background()
	store := openSnapshotHTTPStore(t)
	ws := seedWorkspaceForHTTP(t, ctx, store)
	recorder := snapshots.Recorder{Store: store}
	_, err := recorder.Record(ctx, snapshots.CreateParams{
		WorkspaceID: ws.ID,
		Scope:       "workspace",
		ScopeKey:    ws.Key,
		ObjectType:  "work_item",
		ObjectID:    10,
		ObjectKey:   "task-10",
		Kind:        "manual",
		TriggeredBy: "operator",
		Summary:     "List test",
	})
	if err != nil {
		t.Fatalf("Record() error = %v", err)
	}

	deps := Dependencies{Store: store}
	server := httptest.NewServer(NewOperationalHandler(deps))
	defer server.Close()

	resp, err := http.Get(server.URL + "/api/snapshots?object_type=work_item")
	if err != nil {
		t.Fatalf("GET error: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
	var results []sqlite.Snapshot
	if err := json.NewDecoder(resp.Body).Decode(&results); err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("len(results) = %d, want 1", len(results))
	}
}

func TestSnapshotHandlerSearch(t *testing.T) {
	ctx := context.Background()
	store := openSnapshotHTTPStore(t)
	ws := seedWorkspaceForHTTP(t, ctx, store)
	recorder := snapshots.Recorder{Store: store}
	_, err := recorder.Record(ctx, snapshots.CreateParams{
		WorkspaceID: ws.ID,
		Scope:       "workspace",
		ScopeKey:    ws.Key,
		ObjectType:  "work_item",
		ObjectID:    20,
		ObjectKey:   "task-20",
		Kind:        "manual",
		TriggeredBy: "operator",
		Summary:     "Searchable snapshot",
	})
	if err != nil {
		t.Fatalf("Record() error = %v", err)
	}

	deps := Dependencies{Store: store}
	server := httptest.NewServer(NewOperationalHandler(deps))
	defer server.Close()

	resp, err := http.Get(server.URL + "/api/snapshots/search?q=Searchable")
	if err != nil {
		t.Fatalf("GET error: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
	var results []sqlite.Snapshot
	if err := json.NewDecoder(resp.Body).Decode(&results); err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("len(results) = %d, want 1", len(results))
	}
}

func TestSnapshotHandlerArchive(t *testing.T) {
	ctx := context.Background()
	store := openSnapshotHTTPStore(t)
	ws := seedWorkspaceForHTTP(t, ctx, store)
	recorder := snapshots.Recorder{Store: store}
	snap, err := recorder.Record(ctx, snapshots.CreateParams{
		WorkspaceID: ws.ID,
		Scope:       "workspace",
		ScopeKey:    ws.Key,
		ObjectType:  "work_item",
		ObjectID:    30,
		ObjectKey:   "task-30",
		Kind:        "manual",
		TriggeredBy: "operator",
		Summary:     "Archive test",
	})
	if err != nil {
		t.Fatalf("Record() error = %v", err)
	}

	deps := Dependencies{Store: store}
	server := httptest.NewServer(NewOperationalHandler(deps))
	defer server.Close()

	resp, err := http.Post(server.URL+"/api/snapshots/"+snap.SnapshotKey+"/archive", "application/json", nil)
	if err != nil {
		t.Fatalf("POST error: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
}
