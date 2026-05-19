package factoryengine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"odin-os/internal/core/projects"
	"odin-os/internal/runtime/factory"
	"odin-os/internal/runtime/jobs"
	"odin-os/internal/store/sqlite"
)

func TestServiceFloorStatus(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openEngineStore(t)
	defer store.Close()

	project, _ := store.CreateProject(ctx, sqlite.CreateProjectParams{Key: "floor", Name: "Floor", GitRoot: "/tmp", DefaultBranch: "main"})
	for i, status := range []string{"active", "queued", "waiting", "failed", "closed"} {
		task, _ := store.CreateTask(ctx, sqlite.CreateTaskParams{ProjectID: project.ID, Key: "floor-" + status, Title: "task", Status: "queued", Scope: "project", WorkKind: "factory_lane"})
		store.CreateFactoryRun(ctx, sqlite.CreateFactoryRunParams{WorkItemID: task.ID, LaneType: "generic", CurrentStage: status, Status: status})
		if i < 2 {
			task2, _ := store.CreateTask(ctx, sqlite.CreateTaskParams{ProjectID: project.ID, Key: "floor-" + status + "-2", Title: "task", Status: "queued", Scope: "project", WorkKind: "factory_lane"})
			store.CreateFactoryRun(ctx, sqlite.CreateFactoryRunParams{WorkItemID: task2.ID, LaneType: "generic", CurrentStage: status, Status: status})
		}
	}

	svc := NewService(store, factory.Service{})
	floor, err := svc.FloorStatus(ctx)
	if err != nil {
		t.Fatalf("FloorStatus() error = %v", err)
	}
	if floor.ActiveCount != 2 {
		t.Fatalf("ActiveCount = %d, want 2", floor.ActiveCount)
	}
	if floor.QueuedCount != 2 {
		t.Fatalf("QueuedCount = %d, want 2", floor.QueuedCount)
	}
	if floor.WaitingCount != 1 {
		t.Fatalf("WaitingCount = %d, want 1", floor.WaitingCount)
	}
	if floor.FailedCount != 1 {
		t.Fatalf("FailedCount = %d, want 1", floor.FailedCount)
	}
	if floor.ClosedCount != 1 {
		t.Fatalf("ClosedCount = %d, want 1", floor.ClosedCount)
	}
}

func TestServicePauseAndResume(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openEngineStore(t)
	defer store.Close()

	project, _ := store.CreateProject(ctx, sqlite.CreateProjectParams{Key: "pause", Name: "Pause", GitRoot: "/tmp", DefaultBranch: "main"})
	task, _ := store.CreateTask(ctx, sqlite.CreateTaskParams{ProjectID: project.ID, Key: "pause-1", Title: "task", Status: "queued", Scope: "project", WorkKind: "factory_lane"})
	store.CreateFactoryRun(ctx, sqlite.CreateFactoryRunParams{WorkItemID: task.ID, LaneType: "generic", CurrentStage: "queued", Status: "queued"})
	store.BlockTask(ctx, sqlite.BlockTaskParams{TaskID: task.ID, Reason: "factory_queued"})

	svc := NewService(store, factory.Service{})
	if err := svc.Pause(ctx); err != nil {
		t.Fatalf("Pause() error = %v", err)
	}
	if !svc.Paused {
		t.Fatal("Paused = false, want true")
	}
	if err := svc.Tick(ctx); err != nil {
		t.Fatalf("Tick() while paused error = %v", err)
	}
	fr, _ := store.GetFactoryRunByWorkItem(ctx, task.ID)
	if fr.Status != "queued" {
		t.Fatalf("run status after paused tick = %q, want queued", fr.Status)
	}

	if err := svc.Resume(ctx); err != nil {
		t.Fatalf("Resume() error = %v", err)
	}
	if svc.Paused {
		t.Fatal("Paused = true, want false")
	}
}

func TestServiceRetryRun(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openEngineStore(t)
	defer store.Close()

	project, _ := store.CreateProject(ctx, sqlite.CreateProjectParams{Key: "retry", Name: "Retry", GitRoot: "/tmp", DefaultBranch: "main"})
	task, _ := store.CreateTask(ctx, sqlite.CreateTaskParams{ProjectID: project.ID, Key: "retry-1", Title: "task", Status: "failed", Scope: "project", WorkKind: "factory_lane"})
	run, _ := store.CreateFactoryRun(ctx, sqlite.CreateFactoryRunParams{WorkItemID: task.ID, LaneType: "generic", CurrentStage: "implementation", Status: "failed"})

	svc := NewService(store, factory.Service{})
	if err := svc.RetryRun(ctx, run.ID); err != nil {
		t.Fatalf("RetryRun() error = %v", err)
	}
	fr, _ := store.GetFactoryRun(ctx, run.ID)
	if fr.Status != "queued" {
		t.Fatalf("status = %q, want queued", fr.Status)
	}
	if fr.RetryCount != 1 {
		t.Fatalf("RetryCount = %d, want 1", fr.RetryCount)
	}
}

func TestServiceRetryRunRejectsNonFailed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openEngineStore(t)
	defer store.Close()

	project, _ := store.CreateProject(ctx, sqlite.CreateProjectParams{Key: "retry-ok", Name: "Retry OK", GitRoot: "/tmp", DefaultBranch: "main"})
	task, _ := store.CreateTask(ctx, sqlite.CreateTaskParams{ProjectID: project.ID, Key: "retry-ok-1", Title: "task", Status: "queued", Scope: "project", WorkKind: "factory_lane"})
	run, _ := store.CreateFactoryRun(ctx, sqlite.CreateFactoryRunParams{WorkItemID: task.ID, LaneType: "generic", CurrentStage: "queued", Status: "active"})

	svc := NewService(store, factory.Service{})
	err := svc.RetryRun(ctx, run.ID)
	if err == nil {
		t.Fatal("RetryRun() err = nil, want error")
	}
}

func TestServiceAbortRun(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openEngineStore(t)
	defer store.Close()

	project, _ := store.CreateProject(ctx, sqlite.CreateProjectParams{Key: "abort", Name: "Abort", GitRoot: "/tmp", DefaultBranch: "main"})
	task, _ := store.CreateTask(ctx, sqlite.CreateTaskParams{ProjectID: project.ID, Key: "abort-1", Title: "task", Status: "blocked", Scope: "project", WorkKind: "factory_lane"})
	run, _ := store.CreateFactoryRun(ctx, sqlite.CreateFactoryRunParams{WorkItemID: task.ID, LaneType: "generic", CurrentStage: "queued", Status: "queued"})

	svc := NewService(store, factory.Service{})
	if err := svc.AbortRun(ctx, run.ID); err != nil {
		t.Fatalf("AbortRun() error = %v", err)
	}
	fr, _ := store.GetFactoryRun(ctx, run.ID)
	if fr.Status != "closed" {
		t.Fatalf("status = %q, want closed", fr.Status)
	}
	if fr.CompletedAt == nil {
		t.Fatal("CompletedAt = nil, want non-nil")
	}
	updated, _ := store.GetTask(ctx, task.ID)
	if updated.Status != "queued" {
		t.Fatalf("task status = %q, want queued (requeued by abort)", updated.Status)
	}
}

func TestServiceAbortRunRequeuesBlockedTask(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openEngineStore(t)
	defer store.Close()

	project, _ := store.CreateProject(ctx, sqlite.CreateProjectParams{Key: "abort-rq", Name: "Abort RQ", GitRoot: "/tmp", DefaultBranch: "main"})
	task, _ := store.CreateTask(ctx, sqlite.CreateTaskParams{ProjectID: project.ID, Key: "abort-rq-1", Title: "task", Status: "blocked", Scope: "project", WorkKind: "factory_lane"})
	run, _ := store.CreateFactoryRun(ctx, sqlite.CreateFactoryRunParams{WorkItemID: task.ID, LaneType: "generic", CurrentStage: "queued", Status: "queued"})
	store.RequeueTaskAt(ctx, sqlite.RequeueTaskAtParams{TaskID: task.ID, NextEligibleAt: time.Now().Add(24 * time.Hour)})

	svc := NewService(store, factory.Service{})
	if err := svc.AbortRun(ctx, run.ID); err != nil {
		t.Fatalf("AbortRun() error = %v", err)
	}
	updated, _ := store.GetTask(ctx, task.ID)
	if updated.Status != "queued" {
		t.Fatalf("task status = %q, want queued", updated.Status)
	}
}

func TestServiceTickAdvancesQueuedRun(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openEngineStore(t)
	defer store.Close()

	project, _ := store.CreateProject(ctx, sqlite.CreateProjectParams{Key: "tick", Name: "Tick", GitRoot: "/tmp", DefaultBranch: "main"})
	task, _ := store.CreateTask(ctx, sqlite.CreateTaskParams{ProjectID: project.ID, Key: "tick-1", Title: "task", Status: "queued", Scope: "project", WorkKind: "factory_lane"})
	store.CreateFactoryRun(ctx, sqlite.CreateFactoryRunParams{WorkItemID: task.ID, LaneType: "generic", CurrentStage: "queued", Status: "queued"})
	store.BlockTask(ctx, sqlite.BlockTaskParams{TaskID: task.ID, Reason: "factory_queued"})

	svc := NewService(store, factory.Service{})
	if err := svc.Tick(ctx); err != nil {
		t.Fatalf("Tick() error = %v", err)
	}
	fr, _ := store.GetFactoryRunByWorkItem(ctx, task.ID)
	if fr.Status != "active" {
		t.Fatalf("run status = %q, want active", fr.Status)
	}
	if fr.CurrentStage != "queued" {
		t.Fatalf("current stage = %q, want queued (tracker needs artifacts to advance stage)", fr.CurrentStage)
	}
}

func TestServiceReconcilerClosesTerminalTask(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openEngineStore(t)
	defer store.Close()

	project, _ := store.CreateProject(ctx, sqlite.CreateProjectParams{Key: "recon", Name: "Recon", GitRoot: "/tmp", DefaultBranch: "main"})
	task, _ := store.CreateTask(ctx, sqlite.CreateTaskParams{ProjectID: project.ID, Key: "recon-1", Title: "task", Status: "completed", Scope: "project", WorkKind: "factory_lane"})
	run, _ := store.CreateFactoryRun(ctx, sqlite.CreateFactoryRunParams{WorkItemID: task.ID, LaneType: "generic", CurrentStage: "merge", Status: "active"})

	svc := NewService(store, factory.Service{})
	svc.Reconciler.StaleThreshold = 0
	if err := svc.Tick(ctx); err != nil {
		t.Fatalf("Tick() error = %v", err)
	}
	fr, _ := store.GetFactoryRun(ctx, run.ID)
	if fr.Status != "closed" {
		t.Fatalf("run status = %q, want closed", fr.Status)
	}
	events, _ := store.ListFactoryEventsByRun(ctx, run.ID)
	found := false
	for _, ev := range events {
		if ev.EventType == "reconciler_heal" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected reconciler_heal event")
	}
}

func openEngineStore(t *testing.T) *sqlite.Store {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "odin.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if err := store.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	return store
}

func writeEngineRegistry(t *testing.T) projects.Registry {
	t.Helper()
	root := t.TempDir()
	configPath := filepath.Join(root, "projects.yaml")
	gitRoot := filepath.Join(root, "alpha")
	if err := os.MkdirAll(filepath.Join(gitRoot, ".git"), 0o755); err != nil {
		t.Fatalf("mkdir git root: %v", err)
	}
	configYAML := `
version: 1
projects:
  - key: alpha
    name: Alpha
    git_root: alpha
    default_branch: main
    policy:
      allowed_commands: [status]
`
	if err := os.WriteFile(configPath, []byte(configYAML), 0o644); err != nil {
		t.Fatalf("write registry: %v", err)
	}
	registry, diagnostics, err := projects.Register(configPath)
	if err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if len(diagnostics) != 0 {
		t.Fatalf("Register() diagnostics = %#v", diagnostics)
	}
	return registry
}

func newEngineFactoryService(store *sqlite.Store) factory.Service {
	return factory.Service{
		Store: store,
		Jobs:  jobs.Service{Store: store, Registry: projects.Registry{}},
	}
}
