package factoryengine

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"odin-os/internal/store/sqlite"
)

func TestSchedulerUnblocksRunWhenCapacityAvailable(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "odin.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	project, _ := store.CreateProject(ctx, sqlite.CreateProjectParams{Key: "sched-test", Name: "Sched", GitRoot: "/tmp", DefaultBranch: "main"})
	task, _ := store.CreateTask(ctx, sqlite.CreateTaskParams{ProjectID: project.ID, Key: "sched-1", Title: "task", Status: "queued", Scope: "project", WorkKind: "factory_lane"})
	run, _ := store.CreateFactoryRun(ctx, sqlite.CreateFactoryRunParams{WorkItemID: task.ID, LaneType: "generic", CurrentStage: "queued", Status: "queued"})
	store.BlockTask(ctx, sqlite.BlockTaskParams{TaskID: task.ID, Reason: "factory_queued"})

	scheduler := Scheduler{Store: store, Governor: &CapacityGovernor{Store: store, DefaultLimit: 5}}
	if err := scheduler.Tick(ctx); err != nil {
		t.Fatalf("Tick() error = %v", err)
	}

	updated, _ := store.GetTask(ctx, task.ID)
	if updated.Status != "queued" {
		t.Fatalf("task status = %q, want queued", updated.Status)
	}
	fr, _ := store.GetFactoryRun(ctx, run.ID)
	if fr.Status != "active" {
		t.Fatalf("factory run status = %q, want active", fr.Status)
	}
}

func TestSchedulerDefersWhenAtCapacity(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "odin.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	project, _ := store.CreateProject(ctx, sqlite.CreateProjectParams{Key: "sched-test2", Name: "Sched2", GitRoot: "/tmp", DefaultBranch: "main"})

	for i := 0; i < 5; i++ {
		task, _ := store.CreateTask(ctx, sqlite.CreateTaskParams{ProjectID: project.ID, Key: fmt.Sprintf("sched-%d", i), Title: "task", Status: "queued", Scope: "project", WorkKind: "factory_lane"})
		store.CreateFactoryRun(ctx, sqlite.CreateFactoryRunParams{WorkItemID: task.ID, LaneType: "generic", CurrentStage: "queued", Status: "active"})
	}

	blockedTask, _ := store.CreateTask(ctx, sqlite.CreateTaskParams{ProjectID: project.ID, Key: "sched-blocked", Title: "blocked task", Status: "queued", Scope: "project", WorkKind: "factory_lane"})
	store.CreateFactoryRun(ctx, sqlite.CreateFactoryRunParams{WorkItemID: blockedTask.ID, LaneType: "generic", CurrentStage: "queued", Status: "queued"})
	store.BlockTask(ctx, sqlite.BlockTaskParams{TaskID: blockedTask.ID, Reason: "factory_queued"})

	scheduler := Scheduler{Store: store, Governor: &CapacityGovernor{Store: store, DefaultLimit: 5}}
	if err := scheduler.Tick(ctx); err != nil {
		t.Fatalf("Tick() error = %v", err)
	}

	fr, _ := store.GetFactoryRunByWorkItem(ctx, blockedTask.ID)
	if fr.Status != "waiting" {
		t.Fatalf("factory run status = %q, want waiting", fr.Status)
	}
}
