package sqlite

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func openSnapshotStore(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "odin.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	return store
}

func seedWorkspaceAndProject(t *testing.T, ctx context.Context, store *Store) (Workspace, Project) {
	t.Helper()
	workspace, err := store.CreateWorkspace(ctx, CreateWorkspaceParams{
		Key:  fmt.Sprintf("ws-%d", time.Now().UnixNano()),
		Name: "Test Workspace",
	})
	if err != nil {
		t.Fatalf("CreateWorkspace() error = %v", err)
	}
	project, err := store.CreateProject(ctx, CreateProjectParams{
		Key:           fmt.Sprintf("proj-%d", time.Now().UnixNano()),
		Name:          "Test Project",
		GitRoot:       "/tmp/test",
		DefaultBranch: "main",
	})
	if err != nil {
		t.Fatalf("CreateProject() error = %v", err)
	}
	return workspace, project
}

func TestSnapshotCRUD(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openSnapshotStore(t)
	workspace, project := seedWorkspaceAndProject(t, ctx, store)

	snapshot, err := store.CreateSnapshot(ctx, CreateSnapshotParams{
		WorkspaceID: workspace.ID,
		Scope:       "workspace",
		ScopeKey:    workspace.Key,
		ObjectType:  "pull_request",
		ObjectID:    42,
		ObjectKey:   "pull-request-42",
		Kind:        "manual",
		TriggeredBy: "operator",
		Summary:     "Before auth refactor",
		CapturedAt:  time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("CreateSnapshot() error = %v", err)
	}
	if snapshot.ID == 0 {
		t.Fatal("CreateSnapshot() returned zero ID")
	}
	if snapshot.SnapshotKey == "" {
		t.Fatal("CreateSnapshot() returned empty key")
	}
	if snapshot.Status != "active" {
		t.Fatalf("status = %q, want active", snapshot.Status)
	}

	// Get by key
	byKey, err := store.GetSnapshotByKey(ctx, snapshot.SnapshotKey)
	if err != nil {
		t.Fatalf("GetSnapshotByKey() error = %v", err)
	}
	if byKey.ID != snapshot.ID {
		t.Fatalf("GetSnapshotByKey() ID = %d, want %d", byKey.ID, snapshot.ID)
	}

	// Get by ID
	byID, err := store.GetSnapshotByID(ctx, snapshot.ID)
	if err != nil {
		t.Fatalf("GetSnapshotByID() error = %v", err)
	}
	if byID.ID != snapshot.ID {
		t.Fatalf("GetSnapshotByID() ID = %d, want %d", byID.ID, snapshot.ID)
	}

	// List
	list, err := store.ListSnapshots(ctx, ListSnapshotsParams{
		ObjectType: "pull_request",
		ObjectID:   42,
		Limit:      10,
	})
	if err != nil {
		t.Fatalf("ListSnapshots() error = %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("ListSnapshots() len = %d, want 1", len(list))
	}

	// Archive
	if err := store.ArchiveSnapshot(ctx, snapshot.SnapshotKey); err != nil {
		t.Fatalf("ArchiveSnapshot() error = %v", err)
	}
	archived, err := store.GetSnapshotByKey(ctx, snapshot.SnapshotKey)
	if err != nil {
		t.Fatalf("GetSnapshotByKey() after archive error = %v", err)
	}
	if archived.Status != "archived" {
		t.Fatalf("status after archive = %q, want archived", archived.Status)
	}

	_ = project
}

func TestSnapshotEventsAppendOnly(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openSnapshotStore(t)
	workspace, _ := seedWorkspaceAndProject(t, ctx, store)

	snapshot, err := store.CreateSnapshot(ctx, CreateSnapshotParams{
		WorkspaceID: workspace.ID,
		Scope:       "workspace",
		ScopeKey:    workspace.Key,
		ObjectType:  "work_item",
		ObjectID:    1,
		ObjectKey:   "task-1",
		Kind:        "automatic",
		TriggeredBy: "run_completed",
		Summary:     "Run completed",
	})
	if err != nil {
		t.Fatalf("CreateSnapshot() error = %v", err)
	}

	event1, err := store.CreateSnapshotEvent(ctx, CreateSnapshotEventParams{
		SnapshotID:  snapshot.ID,
		EventType:   "state_captured",
		Actor:       "system",
		PayloadJSON: `{"state_json":"{}"}`,
		OccurredAt:  time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("CreateSnapshotEvent() error = %v", err)
	}

	event2, err := store.CreateSnapshotEvent(ctx, CreateSnapshotEventParams{
		SnapshotID:  snapshot.ID,
		EventType:   "decision_recorded",
		Actor:       "operator",
		PayloadJSON: `{"decision_type":"approve"}`,
		OccurredAt:  time.Now().UTC().Add(time.Second),
	})
	if err != nil {
		t.Fatalf("CreateSnapshotEvent() error = %v", err)
	}

	events, err := store.ListSnapshotEvents(ctx, snapshot.ID)
	if err != nil {
		t.Fatalf("ListSnapshotEvents() error = %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("len(events) = %d, want 2", len(events))
	}
	if events[0].ID != event1.ID {
		t.Fatalf("events[0].ID = %d, want %d", events[0].ID, event1.ID)
	}
	if events[1].ID != event2.ID {
		t.Fatalf("events[1].ID = %d, want %d", events[1].ID, event2.ID)
	}
}

func TestSnapshotMaterializedState(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openSnapshotStore(t)
	workspace, _ := seedWorkspaceAndProject(t, ctx, store)

	snapshot, err := store.CreateSnapshot(ctx, CreateSnapshotParams{
		WorkspaceID: workspace.ID,
		Scope:       "workspace",
		ScopeKey:    workspace.Key,
		ObjectType:  "pull_request",
		ObjectID:    7,
		ObjectKey:   "pr-7",
		Kind:        "manual",
		TriggeredBy: "operator",
		Summary:     "State capture test",
	})
	if err != nil {
		t.Fatalf("CreateSnapshot() error = %v", err)
	}

	state, err := store.CreateSnapshotState(ctx, CreateSnapshotStateParams{
		SnapshotID: snapshot.ID,
		StateJSON:  `{"title":"Test PR","status":"open"}`,
		StateHash:  "abc123",
		CapturedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("CreateSnapshotState() error = %v", err)
	}

	loaded, err := store.GetSnapshotState(ctx, snapshot.ID)
	if err != nil {
		t.Fatalf("GetSnapshotState() error = %v", err)
	}
	if loaded.StateJSON != state.StateJSON {
		t.Fatalf("state_json = %q, want %q", loaded.StateJSON, state.StateJSON)
	}
	if loaded.StateHash != state.StateHash {
		t.Fatalf("state_hash = %q, want %q", loaded.StateHash, state.StateHash)
	}
}

func TestSnapshotDecisionJournal(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openSnapshotStore(t)
	workspace, _ := seedWorkspaceAndProject(t, ctx, store)

	snapshot, err := store.CreateSnapshot(ctx, CreateSnapshotParams{
		WorkspaceID: workspace.ID,
		Scope:       "workspace",
		ScopeKey:    workspace.Key,
		ObjectType:  "approval",
		ObjectID:    99,
		ObjectKey:   "approval-99",
		Kind:        "automatic",
		TriggeredBy: "approval_resolved",
		Summary:     "Approval decision",
	})
	if err != nil {
		t.Fatalf("CreateSnapshot() error = %v", err)
	}

	decision, err := store.CreateSnapshotDecision(ctx, CreateSnapshotDecisionParams{
		SnapshotID:   snapshot.ID,
		DecisionType: "approve",
		Outcome:      "approved",
		Reasoning:    "All checks passed",
		Actor:        "operator",
		DecidedAt:    time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("CreateSnapshotDecision() error = %v", err)
	}

	decisions, err := store.ListSnapshotDecisions(ctx, snapshot.ID)
	if err != nil {
		t.Fatalf("ListSnapshotDecisions() error = %v", err)
	}
	if len(decisions) != 1 {
		t.Fatalf("len(decisions) = %d, want 1", len(decisions))
	}
	if decisions[0].ID != decision.ID {
		t.Fatalf("decision ID = %d, want %d", decisions[0].ID, decision.ID)
	}
	if decisions[0].Reasoning != "All checks passed" {
		t.Fatalf("reasoning = %q, want %q", decisions[0].Reasoning, "All checks passed")
	}
}

func TestSnapshotAnnotations(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openSnapshotStore(t)
	workspace, _ := seedWorkspaceAndProject(t, ctx, store)

	snapshot, err := store.CreateSnapshot(ctx, CreateSnapshotParams{
		WorkspaceID: workspace.ID,
		Scope:       "workspace",
		ScopeKey:    workspace.Key,
		ObjectType:  "run_attempt",
		ObjectID:    5,
		ObjectKey:   "run-5",
		Kind:        "automatic",
		TriggeredBy: "run_completed",
		Summary:     "Run annotation test",
	})
	if err != nil {
		t.Fatalf("CreateSnapshot() error = %v", err)
	}

	note, err := store.CreateSnapshotAnnotation(ctx, CreateSnapshotAnnotationParams{
		SnapshotID:     snapshot.ID,
		AnnotationType: "note",
		Content:        "This was the turning point",
		Actor:          "operator",
	})
	if err != nil {
		t.Fatalf("CreateSnapshotAnnotation() error = %v", err)
	}

	tag, err := store.CreateSnapshotAnnotation(ctx, CreateSnapshotAnnotationParams{
		SnapshotID:     snapshot.ID,
		AnnotationType: "tag",
		Content:        "critical",
		Actor:          "operator",
	})
	if err != nil {
		t.Fatalf("CreateSnapshotAnnotation() error = %v", err)
	}

	annotations, err := store.ListSnapshotAnnotations(ctx, snapshot.ID)
	if err != nil {
		t.Fatalf("ListSnapshotAnnotations() error = %v", err)
	}
	if len(annotations) != 2 {
		t.Fatalf("len(annotations) = %d, want 2", len(annotations))
	}
	if annotations[0].ID != note.ID {
		t.Fatalf("annotation[0].ID = %d, want %d", annotations[0].ID, note.ID)
	}
	if annotations[1].ID != tag.ID {
		t.Fatalf("annotation[1].ID = %d, want %d", annotations[1].ID, tag.ID)
	}
}

func TestSnapshotSearch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openSnapshotStore(t)
	workspace, _ := seedWorkspaceAndProject(t, ctx, store)

	snapshot, err := store.CreateSnapshot(ctx, CreateSnapshotParams{
		WorkspaceID: workspace.ID,
		Scope:       "workspace",
		ScopeKey:    workspace.Key,
		ObjectType:  "work_item",
		ObjectID:    10,
		ObjectKey:   "task-10",
		Kind:        "manual",
		TriggeredBy: "operator",
		Summary:     "Auth refactor snapshot",
	})
	if err != nil {
		t.Fatalf("CreateSnapshot() error = %v", err)
	}

	// Index the snapshot
	if err := store.UpdateSnapshotSearch(ctx, snapshot.ID, "Auth refactor snapshot task-10"); err != nil {
		// FTS5 may not be available; fallback will still work
		t.Logf("UpdateSnapshotSearch() skipped: %v", err)
	}

	results, err := store.SearchSnapshots(ctx, "refactor", 10)
	if err != nil {
		t.Fatalf("SearchSnapshots() error = %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("len(results) = %d, want 1", len(results))
	}
	if results[0].ID != snapshot.ID {
		t.Fatalf("result ID = %d, want %d", results[0].ID, snapshot.ID)
	}
}
