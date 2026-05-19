package autopilot

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"odin-os/internal/runtime/jobs"
	"odin-os/internal/runtime/supervision"
	"odin-os/internal/store/sqlite"
)

func setupTestStore(t *testing.T) *sqlite.Store {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "odin.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	ctx := context.Background()
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	_, err = store.CreateProject(ctx, sqlite.CreateProjectParams{
		Key:  "odin-core",
		Name: "Odin Core",
	})
	if err != nil {
		t.Fatalf("CreateProject() error = %v", err)
	}
	return store
}

func createAutonomousGoal(t *testing.T, store *sqlite.Store, objective string) sqlite.Task {
	t.Helper()
	ctx := context.Background()
	artifact := AutonomousGoalArtifact{
		Type:       "autonomous_goal",
		Version:    1,
		Objective:  objective,
		ProjectKey: "odin-core",
		Plan: GoalPlan{
			Strategy: "direct_work",
		},
		MaxReplan: 3,
	}
	b, _ := json.Marshal(artifact)
	task, err := store.CreateTask(ctx, sqlite.CreateTaskParams{
		ProjectID:     1,
		Title:         objective,
		Key:           "autonomous-goal-" + objective,
		WorkKind:      "autonomous_goal",
		Status:        string(GoalQueued),
		ArtifactsJSON: string(b),
	})
	if err != nil {
		t.Fatalf("CreateTask() error = %v", err)
	}
	return task
}

func TestServiceTickAdvancesGoalFromQueuedToPlanning(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := setupTestStore(t)
	svc := NewService(store, jobs.Service{}, supervision.Service{})
	createAutonomousGoal(t, store, "build-auth-api")

	if err := svc.Tick(ctx); err != nil {
		t.Fatalf("Tick() error = %v", err)
	}

	goals, _ := store.ListTasksByWorkKindAndStatus(ctx, "autonomous_goal", string(GoalPlanning))
	if len(goals) != 1 {
		t.Fatalf("planning goals = %d, want 1", len(goals))
	}
	var artifact AutonomousGoalArtifact
	if err := json.Unmarshal([]byte(goals[0].ArtifactsJSON), &artifact); err != nil {
		t.Fatalf("unmarshal artifact: %v", err)
	}
	if artifact.Type != "autonomous_goal" {
		t.Fatalf("artifact.Type = %q, want autonomous_goal", artifact.Type)
	}
}

func TestServicePausePreventsTickAdvances(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := setupTestStore(t)
	svc := NewService(store, jobs.Service{}, supervision.Service{})
	svc.Pause()
	createAutonomousGoal(t, store, "build-auth-api")

	if err := svc.Tick(ctx); err != nil {
		t.Fatalf("Tick() error = %v", err)
	}

	goals, _ := store.ListTasksByWorkKindAndStatus(ctx, "autonomous_goal", string(GoalQueued))
	if len(goals) != 1 {
		t.Fatalf("queued goals = %d, want 1", len(goals))
	}
}

func TestServiceTickHandlesPlannerError(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := setupTestStore(t)
	svc := NewService(store, jobs.Service{}, supervision.Service{})
	svc.Planner = &errorPlanner{}
	createAutonomousGoal(t, store, "build-auth-api")

	if err := svc.Tick(ctx); err == nil {
		t.Fatal("expected error from planner, got nil")
	}
}

type errorPlanner struct{}

func (p *errorPlanner) Plan(ctx context.Context, objective string, projectKey string) (AutonomousGoalArtifact, error) {
	return AutonomousGoalArtifact{}, fmt.Errorf("planned failure")
}

func TestServiceTickHandlesMultipleGoals(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := setupTestStore(t)
	svc := NewService(store, jobs.Service{}, supervision.Service{})
	createAutonomousGoal(t, store, "goal-a")
	createAutonomousGoal(t, store, "goal-b")
	createAutonomousGoal(t, store, "goal-c")

	if err := svc.Tick(ctx); err != nil {
		t.Fatalf("Tick() error = %v", err)
	}

	planning, _ := store.ListTasksByWorkKindAndStatus(ctx, "autonomous_goal", string(GoalPlanning))
	if len(planning) != 3 {
		t.Fatalf("planning goals = %d, want 3", len(planning))
	}
}

func TestServiceResumeAfterPause(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := setupTestStore(t)
	svc := NewService(store, jobs.Service{}, supervision.Service{})
	svc.Pause()
	svc.Resume()
	createAutonomousGoal(t, store, "build-auth-api")

	if err := svc.Tick(ctx); err != nil {
		t.Fatalf("Tick() error = %v", err)
	}

	goals, _ := store.ListTasksByWorkKindAndStatus(ctx, "autonomous_goal", string(GoalPlanning))
	if len(goals) != 1 {
		t.Fatalf("planning goals = %d, want 1", len(goals))
	}
}

func TestServiceTickHandlesMalformedArtifactsJSON(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := setupTestStore(t)
	svc := NewService(store, jobs.Service{}, supervision.Service{})

	_, err := store.CreateTask(ctx, sqlite.CreateTaskParams{
		ProjectID:     1,
		Title:         "bad-artifact",
		Key:           "autonomous-goal-bad",
		WorkKind:      "autonomous_goal",
		Status:        string(GoalQueued),
		ArtifactsJSON: "not-json",
	})
	if err != nil {
		t.Fatalf("CreateTask() error = %v", err)
	}

	if err := svc.Tick(ctx); err != nil {
		t.Fatalf("Tick() error = %v", err)
	}

	goals, _ := store.ListTasksByWorkKindAndStatus(ctx, "autonomous_goal", string(GoalPlanning))
	if len(goals) != 1 {
		t.Fatalf("planning goals = %d, want 1", len(goals))
	}
}
