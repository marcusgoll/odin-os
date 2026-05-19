package sqlite

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func openFactoryThroughputStore(t *testing.T) *Store {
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

func seedTaskForFactoryRun(t *testing.T, ctx context.Context, store *Store) Task {
	t.Helper()
	key := fmt.Sprintf("alpha-%d", time.Now().UnixNano())
	project, err := store.CreateProject(ctx, CreateProjectParams{
		Key:           key,
		Name:          "Alpha",
		GitRoot:       "/tmp/alpha",
		DefaultBranch: "main",
	})
	if err != nil {
		t.Fatalf("CreateProject() error = %v", err)
	}
	task, err := store.CreateTask(ctx, CreateTaskParams{
		ProjectID: project.ID,
		Key:       fmt.Sprintf("factory-test-%d", time.Now().UnixNano()),
		Title:     "factory test task",
		Status:    "queued",
		Scope:     "project",
		WorkKind:  "factory_lane",
	})
	if err != nil {
		t.Fatalf("CreateTask() error = %v", err)
	}
	return task
}

func TestCreateFactoryRun(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openFactoryThroughputStore(t)
	task := seedTaskForFactoryRun(t, ctx, store)

	run, err := store.CreateFactoryRun(ctx, CreateFactoryRunParams{
		WorkItemID:   task.ID,
		LaneType:     "generic",
		CurrentStage: "queued",
		Status:       "queued",
	})
	if err != nil {
		t.Fatalf("CreateFactoryRun() error = %v", err)
	}
	if run.ID == 0 {
		t.Fatal("CreateFactoryRun() returned zero ID")
	}
	if run.Status != "queued" {
		t.Fatalf("status = %q, want queued", run.Status)
	}
}

func TestGetFactoryRun(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openFactoryThroughputStore(t)
	task := seedTaskForFactoryRun(t, ctx, store)

	created, _ := store.CreateFactoryRun(ctx, CreateFactoryRunParams{
		WorkItemID: task.ID, LaneType: "generic", CurrentStage: "queued", Status: "queued",
	})
	got, err := store.GetFactoryRun(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetFactoryRun() error = %v", err)
	}
	if got.ID != created.ID {
		t.Fatalf("ID = %d, want %d", got.ID, created.ID)
	}
}

func TestGetFactoryRunByWorkItem(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openFactoryThroughputStore(t)
	task := seedTaskForFactoryRun(t, ctx, store)

	store.CreateFactoryRun(ctx, CreateFactoryRunParams{
		WorkItemID: task.ID, LaneType: "generic", CurrentStage: "queued", Status: "queued",
	})
	got, err := store.GetFactoryRunByWorkItem(ctx, task.ID)
	if err != nil {
		t.Fatalf("GetFactoryRunByWorkItem() error = %v", err)
	}
	if got.WorkItemID != task.ID {
		t.Fatalf("WorkItemID = %d, want %d", got.WorkItemID, task.ID)
	}
}

func TestUpdateFactoryRunStatus(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openFactoryThroughputStore(t)
	task := seedTaskForFactoryRun(t, ctx, store)

	created, _ := store.CreateFactoryRun(ctx, CreateFactoryRunParams{
		WorkItemID: task.ID, LaneType: "generic", CurrentStage: "queued", Status: "queued",
	})
	updated, err := store.UpdateFactoryRunStatus(ctx, UpdateFactoryRunStatusParams{
		ID: created.ID, CurrentStage: "admitted", Status: "active", RetryCount: 0,
	})
	if err != nil {
		t.Fatalf("UpdateFactoryRunStatus() error = %v", err)
	}
	if updated.Status != "active" {
		t.Fatalf("status = %q, want active", updated.Status)
	}
	if updated.CurrentStage != "admitted" {
		t.Fatalf("current_stage = %q, want admitted", updated.CurrentStage)
	}
}

func TestListFactoryRunsByStatus(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openFactoryThroughputStore(t)

	for i := 0; i < 3; i++ {
		task := seedTaskForFactoryRun(t, ctx, store)
		store.CreateFactoryRun(ctx, CreateFactoryRunParams{
			WorkItemID: task.ID, LaneType: "generic", CurrentStage: "queued", Status: "queued",
		})
	}

	runs, err := store.ListFactoryRunsByStatus(ctx, "queued")
	if err != nil {
		t.Fatalf("ListFactoryRunsByStatus() error = %v", err)
	}
	if len(runs) != 3 {
		t.Fatalf("len(runs) = %d, want 3", len(runs))
	}
}

func TestCountActiveFactoryRuns(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openFactoryThroughputStore(t)
	task := seedTaskForFactoryRun(t, ctx, store)

	store.CreateFactoryRun(ctx, CreateFactoryRunParams{
		WorkItemID: task.ID, LaneType: "generic", CurrentStage: "queued", Status: "active",
	})

	count, err := store.CountActiveFactoryRuns(ctx)
	if err != nil {
		t.Fatalf("CountActiveFactoryRuns() error = %v", err)
	}
	if count != 1 {
		t.Fatalf("count = %d, want 1", count)
	}
}

func TestGetFactoryStages(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openFactoryThroughputStore(t)

	stages, err := store.GetFactoryStages(ctx, "generic")
	if err != nil {
		t.Fatalf("GetFactoryStages() error = %v", err)
	}
	if len(stages) != 11 {
		t.Fatalf("len(stages) = %d, want 11", len(stages))
	}
	if stages[0].StageName != "queued" {
		t.Fatalf("first stage = %q, want queued", stages[0].StageName)
	}
}

func TestGetFactoryStage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openFactoryThroughputStore(t)

	stage, err := store.GetFactoryStage(ctx, "generic", "implementation")
	if err != nil {
		t.Fatalf("GetFactoryStage() error = %v", err)
	}
	if stage.MaxActive != 3 {
		t.Fatalf("max_active = %d, want 3", stage.MaxActive)
	}
}

func TestFactoryDelegationCRUD(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openFactoryThroughputStore(t)
	task := seedTaskForFactoryRun(t, ctx, store)
	run, _ := store.CreateFactoryRun(ctx, CreateFactoryRunParams{
		WorkItemID: task.ID, LaneType: "generic", CurrentStage: "queued", Status: "queued",
	})

	del, err := store.CreateFactoryDelegation(ctx, CreateFactoryDelegationParams{
		FactoryRunID: run.ID, Stage: "implementation",
	})
	if err != nil {
		t.Fatalf("CreateFactoryDelegation() error = %v", err)
	}
	if del.ID == 0 {
		t.Fatal("CreateFactoryDelegation() returned zero ID")
	}

	updated, err := store.UpdateFactoryDelegationCompleted(ctx, del.ID, "success", time.Now())
	if err != nil {
		t.Fatalf("UpdateFactoryDelegationCompleted() error = %v", err)
	}
	if updated.Outcome != "success" {
		t.Fatalf("outcome = %q, want success", updated.Outcome)
	}

	count, err := store.CountActiveFactoryDelegationsByStage(ctx, "implementation")
	if err != nil {
		t.Fatalf("CountActiveFactoryDelegationsByStage() error = %v", err)
	}
	if count != 0 {
		t.Fatalf("count = %d, want 0", count)
	}
}

func TestFactoryEventCRUD(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openFactoryThroughputStore(t)
	task := seedTaskForFactoryRun(t, ctx, store)
	run, _ := store.CreateFactoryRun(ctx, CreateFactoryRunParams{
		WorkItemID: task.ID, LaneType: "generic", CurrentStage: "queued", Status: "queued",
	})

	evt, err := store.CreateFactoryEvent(ctx, CreateFactoryEventParams{
		FactoryRunID: run.ID, EventType: "stage_admitted", Payload: `{"stage":"queued"}`,
		OccurredAt: time.Now(),
	})
	if err != nil {
		t.Fatalf("CreateFactoryEvent() error = %v", err)
	}
	if evt.ID == 0 {
		t.Fatal("CreateFactoryEvent() returned zero ID")
	}

	events, err := store.ListFactoryEventsByRun(ctx, run.ID)
	if err != nil {
		t.Fatalf("ListFactoryEventsByRun() error = %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("len(events) = %d, want 1", len(events))
	}
}
