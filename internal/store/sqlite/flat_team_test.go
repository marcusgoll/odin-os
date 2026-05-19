package sqlite

import (
	"context"
	"path/filepath"
	"testing"
)

func TestTaskMessageCRUD(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "odin.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	project, err := store.CreateProject(ctx, CreateProjectParams{
		Key:           "test-project",
		Name:          "Test Project",
		Scope:         "project",
		GitRoot:       ".",
		DefaultBranch: "main",
		ManifestPath:  "config/projects.yaml",
	})
	if err != nil {
		t.Fatalf("CreateProject() error = %v", err)
	}

	task, err := store.CreateTask(ctx, CreateTaskParams{
		ProjectID: project.ID,
		Key:       "test-task-msg",
		Title:     "Test Task Messages",
		Status:    "queued",
		Scope:     "project",
		ActionKey: "run_task",
	})
	if err != nil {
		t.Fatalf("CreateTask() error = %v", err)
	}

	msg, err := store.CreateTaskMessage(ctx, CreateTaskMessageParams{
		TaskID:      task.ID,
		MessageType: "proposal",
		Payload:     `{"content":"hello"}`,
	})
	if err != nil {
		t.Fatalf("CreateTaskMessage() error = %v", err)
	}
	if msg.ID == 0 {
		t.Fatal("CreateTaskMessage() ID = 0")
	}
	if msg.TaskID != task.ID {
		t.Fatalf("CreateTaskMessage() TaskID = %d, want %d", msg.TaskID, task.ID)
	}
	if msg.MessageType != "proposal" {
		t.Fatalf("CreateTaskMessage() MessageType = %q, want %q", msg.MessageType, "proposal")
	}

	messages, err := store.ListTaskMessages(ctx, ListTaskMessagesParams{TaskID: task.ID})
	if err != nil {
		t.Fatalf("ListTaskMessages() error = %v", err)
	}
	if len(messages) != 1 {
		t.Fatalf("ListTaskMessages() len = %d, want 1", len(messages))
	}
	if messages[0].Payload != `{"content":"hello"}` {
		t.Fatalf("ListTaskMessages() Payload = %q, want %q", messages[0].Payload, `{"content":"hello"}`)
	}
}

func TestTeamTaskCRUD(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "odin.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	project, err := store.CreateProject(ctx, CreateProjectParams{
		Key:           "test-project",
		Name:          "Test Project",
		Scope:         "project",
		GitRoot:       ".",
		DefaultBranch: "main",
		ManifestPath:  "config/projects.yaml",
	})
	if err != nil {
		t.Fatalf("CreateProject() error = %v", err)
	}

	task, err := store.CreateTask(ctx, CreateTaskParams{
		ProjectID: project.ID,
		Key:       "test-team-task",
		Title:     "Test Team Task",
		Status:    "running",
		Scope:     "project",
		ActionKey: "run_task",
	})
	if err != nil {
		t.Fatalf("CreateTask() error = %v", err)
	}

	tt, err := store.CreateTeamTask(ctx, CreateTeamTaskParams{
		TaskID:            task.ID,
		ConvergencePolicy: "consensus_required",
	})
	if err != nil {
		t.Fatalf("CreateTeamTask() error = %v", err)
	}
	if tt.TaskID != task.ID {
		t.Fatalf("CreateTeamTask() TaskID = %d, want %d", tt.TaskID, task.ID)
	}
	if tt.ConvergencePolicy != "consensus_required" {
		t.Fatalf("CreateTeamTask() ConvergencePolicy = %q, want %q", tt.ConvergencePolicy, "consensus_required")
	}

	got, err := store.GetTeamTask(ctx, task.ID)
	if err != nil {
		t.Fatalf("GetTeamTask() error = %v", err)
	}
	if got.TaskID != tt.TaskID {
		t.Fatalf("GetTeamTask() TaskID = %d, want %d", got.TaskID, tt.TaskID)
	}
	if got.ConvergencePolicy != tt.ConvergencePolicy {
		t.Fatalf("GetTeamTask() ConvergencePolicy = %q, want %q", got.ConvergencePolicy, tt.ConvergencePolicy)
	}
	if got.CreatedAt.IsZero() {
		t.Fatal("GetTeamTask() CreatedAt is zero")
	}

	if err := store.UpdateTeamTaskConvergencePolicy(ctx, task.ID, "any_passes"); err != nil {
		t.Fatalf("UpdateTeamTaskConvergencePolicy() error = %v", err)
	}

	got, err = store.GetTeamTask(ctx, task.ID)
	if err != nil {
		t.Fatalf("GetTeamTask() after update error = %v", err)
	}
	if got.ConvergencePolicy != "any_passes" {
		t.Fatalf("GetTeamTask() after update ConvergencePolicy = %q, want %q", got.ConvergencePolicy, "any_passes")
	}
}

func TestFinishRunOnly(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "odin.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	project, err := store.CreateProject(ctx, CreateProjectParams{
		Key:           "test-project",
		Name:          "Test Project",
		Scope:         "project",
		GitRoot:       ".",
		DefaultBranch: "main",
		ManifestPath:  "config/projects.yaml",
	})
	if err != nil {
		t.Fatalf("CreateProject() error = %v", err)
	}

	task, err := store.CreateTask(ctx, CreateTaskParams{
		ProjectID: project.ID,
		Key:       "test-finish-run-only",
		Title:     "Test Finish Run Only",
		Status:    "running",
		Scope:     "project",
		ActionKey: "run_task",
	})
	if err != nil {
		t.Fatalf("CreateTask() error = %v", err)
	}

	run, err := store.StartRun(ctx, StartRunParams{
		TaskID:   task.ID,
		Executor: "codex_headless",
		Attempt:  1,
		Status:   "running",
	})
	if err != nil {
		t.Fatalf("StartRun() error = %v", err)
	}

	finishedRun, err := store.FinishRunOnly(ctx, run.ID, "completed", "done", "[]")
	if err != nil {
		t.Fatalf("FinishRunOnly() error = %v", err)
	}
	if finishedRun.Status != "completed" {
		t.Fatalf("FinishRunOnly() Status = %q, want %q", finishedRun.Status, "completed")
	}
	if finishedRun.Summary != "done" {
		t.Fatalf("FinishRunOnly() Summary = %q, want %q", finishedRun.Summary, "done")
	}

	updatedTask, err := store.GetTask(ctx, task.ID)
	if err != nil {
		t.Fatalf("GetTask() error = %v", err)
	}
	if updatedTask.Status != "running" {
		t.Fatalf("GetTask() Status = %q, want %q", updatedTask.Status, "running")
	}
}
