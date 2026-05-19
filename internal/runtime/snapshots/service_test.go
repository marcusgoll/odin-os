package snapshots

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"odin-os/internal/store/sqlite"
)

func openServiceStore(t *testing.T) *sqlite.Store {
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

func seedWorkspace(t *testing.T, ctx context.Context, store *sqlite.Store) sqlite.Workspace {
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

func TestRecorderCreatesSnapshotWithState(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openServiceStore(t)
	ws := seedWorkspace(t, ctx, store)

	recorder := Recorder{Store: store}
	snapshot, err := recorder.Record(ctx, CreateParams{
		WorkspaceID: ws.ID,
		Scope:       "workspace",
		ScopeKey:    ws.Key,
		ObjectType:  "pull_request",
		ObjectID:    42,
		ObjectKey:   "pr-42",
		Kind:        "manual",
		TriggeredBy: "operator",
		Summary:     "Before auth refactor",
		StateJSON:   `{"title":"Auth Refactor","status":"open"}`,
		CapturedAt:  time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("Record() error = %v", err)
	}
	if snapshot.ID == 0 {
		t.Fatal("Record() returned zero ID")
	}
	if snapshot.Kind != "manual" {
		t.Fatalf("kind = %q, want manual", snapshot.Kind)
	}

	// Verify state was materialized
	state, err := store.GetSnapshotState(ctx, snapshot.ID)
	if err != nil {
		t.Fatalf("GetSnapshotState() error = %v", err)
	}
	if state.StateJSON != `{"title":"Auth Refactor","status":"open"}` {
		t.Fatalf("state_json = %q, want auth refactor JSON", state.StateJSON)
	}

	// Verify event was recorded
	events, err := store.ListSnapshotEvents(ctx, snapshot.ID)
	if err != nil {
		t.Fatalf("ListSnapshotEvents() error = %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("len(events) = %d, want 1", len(events))
	}
	if events[0].EventType != "state_captured" {
		t.Fatalf("event_type = %q, want state_captured", events[0].EventType)
	}
}

func TestRecorderCreatesSnapshotWithDecision(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openServiceStore(t)
	ws := seedWorkspace(t, ctx, store)

	recorder := Recorder{Store: store}
	snapshot, err := recorder.Record(ctx, CreateParams{
		WorkspaceID: ws.ID,
		Scope:       "workspace",
		ScopeKey:    ws.Key,
		ObjectType:  "approval",
		ObjectID:    99,
		ObjectKey:   "approval-99",
		Kind:        "automatic",
		TriggeredBy: "approval_resolved",
		Summary:     "Approval approved",
		Decision: &DecisionInput{
			DecisionType: "approve",
			Outcome:      "approved",
			Reasoning:    "All checks passed",
			Actor:        "operator",
		},
		CapturedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("Record() error = %v", err)
	}

	// Verify decision was materialized
	decisions, err := store.ListSnapshotDecisions(ctx, snapshot.ID)
	if err != nil {
		t.Fatalf("ListSnapshotDecisions() error = %v", err)
	}
	if len(decisions) != 1 {
		t.Fatalf("len(decisions) = %d, want 1", len(decisions))
	}
	if decisions[0].DecisionType != "approve" {
		t.Fatalf("decision_type = %q, want approve", decisions[0].DecisionType)
	}

	// Verify event type
	events, err := store.ListSnapshotEvents(ctx, snapshot.ID)
	if err != nil {
		t.Fatalf("ListSnapshotEvents() error = %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("len(events) = %d, want 1", len(events))
	}
	if events[0].EventType != "decision_recorded" {
		t.Fatalf("event_type = %q, want decision_recorded", events[0].EventType)
	}
}

func TestServiceShow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openServiceStore(t)
	ws := seedWorkspace(t, ctx, store)

	recorder := Recorder{Store: store}
	snapshot, err := recorder.Record(ctx, CreateParams{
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
		CapturedAt:  time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("Record() error = %v", err)
	}

	svc := Service{Store: store}
	view, err := svc.Show(ctx, snapshot.SnapshotKey)
	if err != nil {
		t.Fatalf("Show() error = %v", err)
	}
	if view.Snapshot.ID != snapshot.ID {
		t.Fatalf("view.Snapshot.ID = %d, want %d", view.Snapshot.ID, snapshot.ID)
	}
	if view.State == nil {
		t.Fatal("Show() returned nil State")
	}
	if len(view.Events) != 1 {
		t.Fatalf("len(view.Events) = %d, want 1", len(view.Events))
	}
}

func TestServiceSearch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openServiceStore(t)
	ws := seedWorkspace(t, ctx, store)

	recorder := Recorder{Store: store}
	_, err := recorder.Record(ctx, CreateParams{
		WorkspaceID: ws.ID,
		Scope:       "workspace",
		ScopeKey:    ws.Key,
		ObjectType:  "work_item",
		ObjectID:    10,
		ObjectKey:   "task-10",
		Kind:        "manual",
		TriggeredBy: "operator",
		Summary:     "Auth refactor snapshot",
		CapturedAt:  time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("Record() error = %v", err)
	}

	svc := Service{Store: store}
	results, err := svc.Search(ctx, "refactor", 10)
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("len(results) = %d, want 1", len(results))
	}
}

func TestServiceAnnotate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openServiceStore(t)
	ws := seedWorkspace(t, ctx, store)

	recorder := Recorder{Store: store}
	snapshot, err := recorder.Record(ctx, CreateParams{
		WorkspaceID: ws.ID,
		Scope:       "workspace",
		ScopeKey:    ws.Key,
		ObjectType:  "run_attempt",
		ObjectID:    5,
		ObjectKey:   "run-5",
		Kind:        "automatic",
		TriggeredBy: "run_completed",
		Summary:     "Run annotation test",
		CapturedAt:  time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("Record() error = %v", err)
	}

	svc := Service{Store: store}
	if err := svc.Annotate(ctx, snapshot.SnapshotKey, "note", "This was the turning point", "operator"); err != nil {
		t.Fatalf("Annotate() error = %v", err)
	}

	annotations, err := store.ListSnapshotAnnotations(ctx, snapshot.ID)
	if err != nil {
		t.Fatalf("ListSnapshotAnnotations() error = %v", err)
	}
	if len(annotations) != 1 {
		t.Fatalf("len(annotations) = %d, want 1", len(annotations))
	}
	if annotations[0].Content != "This was the turning point" {
		t.Fatalf("content = %q, want %q", annotations[0].Content, "This was the turning point")
	}
}

func TestServiceArchive(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openServiceStore(t)
	ws := seedWorkspace(t, ctx, store)

	recorder := Recorder{Store: store}
	snapshot, err := recorder.Record(ctx, CreateParams{
		WorkspaceID: ws.ID,
		Scope:       "workspace",
		ScopeKey:    ws.Key,
		ObjectType:  "work_item",
		ObjectID:    7,
		ObjectKey:   "task-7",
		Kind:        "manual",
		TriggeredBy: "operator",
		Summary:     "Archive test",
		CapturedAt:  time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("Record() error = %v", err)
	}

	svc := Service{Store: store}
	if err := svc.Archive(ctx, snapshot.SnapshotKey); err != nil {
		t.Fatalf("Archive() error = %v", err)
	}

	archived, err := store.GetSnapshotByKey(ctx, snapshot.SnapshotKey)
	if err != nil {
		t.Fatalf("GetSnapshotByKey() error = %v", err)
	}
	if archived.Status != "archived" {
		t.Fatalf("status = %q, want archived", archived.Status)
	}
}
