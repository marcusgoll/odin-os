package autopilot

import (
	"context"
	"encoding/json"
	"testing"

	"odin-os/internal/runtime/jobs"
	"odin-os/internal/runtime/supervision"
	"odin-os/internal/store/sqlite"
)

func TestEndToEndGoalLifecycle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := setupTestStore(t)
	svc := NewService(store, jobs.Service{}, supervision.Service{})

	// 1. Create queued goal
	parent := createAutonomousGoal(t, store, "build auth API")

	// 2. queued → planning
	if err := svc.Tick(ctx); err != nil {
		t.Fatalf("Tick queued→planning error: %v", err)
	}
	parent, _ = store.GetTask(ctx, parent.ID)
	if parent.Status != string(GoalPlanning) {
		t.Fatalf("status = %q, want planning", parent.Status)
	}

	// 3. planning → plan_review
	if err := svc.Tick(ctx); err != nil {
		t.Fatalf("Tick planning→plan_review error: %v", err)
	}
	parent, _ = store.GetTask(ctx, parent.ID)
	if parent.Status != string(GoalPlanReview) {
		t.Fatalf("status = %q, want plan_review", parent.Status)
	}

	// 4. plan_review → running (children dispatched)
	if err := svc.Tick(ctx); err != nil {
		t.Fatalf("Tick plan_review→running error: %v", err)
	}
	parent, _ = store.GetTask(ctx, parent.ID)
	if parent.Status != string(GoalRunning) {
		t.Fatalf("status = %q, want running", parent.Status)
	}
	var artifact AutonomousGoalArtifact
	if err := json.Unmarshal([]byte(parent.ArtifactsJSON), &artifact); err != nil {
		t.Fatalf("unmarshal artifact: %v", err)
	}
	if len(artifact.ChildWorkItems) == 0 {
		t.Fatal("expected children, got none")
	}

	// 5. running → monitoring
	if err := svc.Tick(ctx); err != nil {
		t.Fatalf("Tick running→monitoring error: %v", err)
	}
	parent, _ = store.GetTask(ctx, parent.ID)
	if parent.Status != string(GoalMonitoring) {
		t.Fatalf("status = %q, want monitoring", parent.Status)
	}

	// 6. Complete children
	for _, childKey := range artifact.ChildWorkItems {
		child, _ := store.GetTaskByProjectAndKey(ctx, parent.ProjectID, childKey)
		store.UpdateTaskStatus(ctx, sqlite.UpdateTaskStatusParams{
			TaskID: child.ID,
			Status: "completed",
		})
	}

	// 7. monitoring → completed
	if err := svc.Tick(ctx); err != nil {
		t.Fatalf("Tick monitoring→completed error: %v", err)
	}
	parent, _ = store.GetTask(ctx, parent.ID)
	if parent.Status != string(GoalCompleted) {
		t.Fatalf("status = %q, want completed", parent.Status)
	}
}

func TestEndToEndReplanningPath(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := setupTestStore(t)
	svc := NewService(store, jobs.Service{}, supervision.Service{})

	parent := createAutonomousGoal(t, store, "build auth API")

	// Advance to monitoring with children
	for i := 0; i < 4; i++ {
		if err := svc.Tick(ctx); err != nil {
			t.Fatalf("Tick %d error: %v", i, err)
		}
	}
	parent, _ = store.GetTask(ctx, parent.ID)
	if parent.Status != string(GoalMonitoring) {
		t.Fatalf("status = %q, want monitoring", parent.Status)
	}

	var artifact AutonomousGoalArtifact
	if err := json.Unmarshal([]byte(parent.ArtifactsJSON), &artifact); err != nil {
		t.Fatalf("unmarshal artifact: %v", err)
	}

	// Fail a child
	child, _ := store.GetTaskByProjectAndKey(ctx, parent.ProjectID, artifact.ChildWorkItems[0])
	store.UpdateTaskStatus(ctx, sqlite.UpdateTaskStatusParams{
		TaskID: child.ID,
		Status: "failed",
	})

	// monitoring → replanning
	if err := svc.Tick(ctx); err != nil {
		t.Fatalf("Tick monitoring→replanning error: %v", err)
	}
	parent, _ = store.GetTask(ctx, parent.ID)
	if parent.Status != string(GoalReplanning) {
		t.Fatalf("status = %q, want replanning", parent.Status)
	}

	// replanning → plan_review
	if err := svc.Tick(ctx); err != nil {
		t.Fatalf("Tick replanning→plan_review error: %v", err)
	}
	parent, _ = store.GetTask(ctx, parent.ID)
	if parent.Status != string(GoalPlanReview) {
		t.Fatalf("status = %q, want plan_review", parent.Status)
	}
}

func TestEndToEndMaxReplanFails(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := setupTestStore(t)
	svc := NewService(store, jobs.Service{}, supervision.Service{})

	parent := createAutonomousGoal(t, store, "build auth API")

	// Advance to monitoring
	for i := 0; i < 4; i++ {
		if err := svc.Tick(ctx); err != nil {
			t.Fatalf("Tick %d error: %v", i, err)
		}
	}

	var artifact AutonomousGoalArtifact
	if err := json.Unmarshal([]byte(parent.ArtifactsJSON), &artifact); err != nil {
		t.Fatalf("unmarshal artifact: %v", err)
	}

	// Fail and replan up to max
	for cycle := 0; cycle < 4; cycle++ {
		parent, _ = store.GetTask(ctx, parent.ID)
		if parent.Status != string(GoalMonitoring) {
			if parent.Status == string(GoalFailed) {
				break
			}
			t.Fatalf("unexpected status %q at cycle %d", parent.Status, cycle)
		}

		var art AutonomousGoalArtifact
		json.Unmarshal([]byte(parent.ArtifactsJSON), &art)
		for _, key := range art.ChildWorkItems {
			child, _ := store.GetTaskByProjectAndKey(ctx, parent.ProjectID, key)
			store.UpdateTaskStatus(ctx, sqlite.UpdateTaskStatusParams{
				TaskID: child.ID,
				Status: "failed",
			})
		}
		if err := svc.Tick(ctx); err != nil {
			t.Fatalf("Tick cycle %d error: %v", cycle, err)
		}
		if err := svc.Tick(ctx); err != nil {
			t.Fatalf("Tick cycle %d replan error: %v", cycle, err)
		}
		// Advance back to monitoring through plan_review and running
		for i := 0; i < 3; i++ {
			if err := svc.Tick(ctx); err != nil {
				t.Fatalf("Tick cycle %d advance error: %v", cycle, err)
			}
		}
	}

	parent, _ = store.GetTask(ctx, parent.ID)
	if parent.Status != string(GoalFailed) {
		t.Fatalf("expected failed after max replans, got %q", parent.Status)
	}
}
