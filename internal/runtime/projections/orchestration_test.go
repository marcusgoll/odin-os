package projections_test

import (
	"context"
	"testing"

	"odin-os/internal/runtime/projections"
	"odin-os/internal/store/sqlite"
)

func TestOrchestrationProjectionIncludesReviewerAndShippingGate(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openObservabilityStore(t)
	defer store.Close()

	workspace, project, initiative, companion := seedCompanionSwarmState(t, ctx, store)
	parentTask, err := store.CreateTask(ctx, sqlite.CreateTaskParams{
		ProjectID:     project.ID,
		Key:           "orchestration-plan-ship-feature",
		Title:         "Ship feature",
		ActionKey:     "orchestrate",
		Status:        "completed",
		Scope:         "project",
		RequestedBy:   "operator",
		WorkspaceID:   &workspace.ID,
		InitiativeID:  &initiative.ID,
		CompanionID:   &companion.ID,
		WorkKind:      "orchestration_plan",
		ArtifactsJSON: `["legacy-ref",{"type":"orchestration_plan","version":2},{"type":"orchestration_shipping_gate","reviewer_state":"received","verification_state":"received","shipping_gate":"ready","terminal_reason":"orchestration_shipping_ready"}]`,
	})
	if err != nil {
		t.Fatalf("CreateTask(orchestration) error = %v", err)
	}
	parentTask, err = store.UpdateTaskStatus(ctx, sqlite.UpdateTaskStatusParams{
		TaskID:         parentTask.ID,
		Status:         "completed",
		Summary:        "Shipping ready",
		TerminalReason: "orchestration_shipping_ready",
		ArtifactsJSON:  parentTask.ArtifactsJSON,
	})
	if err != nil {
		t.Fatalf("UpdateTaskStatus(orchestration) error = %v", err)
	}

	implementation, err := store.CreateDelegation(ctx, sqlite.CreateDelegationParams{
		ParentTaskID:    parentTask.ID,
		ProjectID:       project.ID,
		Scope:           parentTask.Scope,
		DelegationKey:   "implementation",
		Role:            "executor",
		ActionClass:     "mutation",
		ActionKey:       "implement",
		MutationMode:    "isolated_worktree",
		Status:          "completed",
		ConvergenceMode: "review_gate",
		ArtifactTarget:  "branch",
		Executor:        "codex",
		DetailsJSON:     `{"objective":"implement"}`,
	})
	if err != nil {
		t.Fatalf("CreateDelegation(implementation) error = %v", err)
	}
	review, err := store.CreateDelegation(ctx, sqlite.CreateDelegationParams{
		ParentTaskID:    parentTask.ID,
		ProjectID:       project.ID,
		Scope:           parentTask.Scope,
		DelegationKey:   "review",
		Role:            "final-reviewer",
		ActionClass:     "analysis",
		ActionKey:       "review",
		MutationMode:    "read_only",
		Status:          "completed",
		ConvergenceMode: "review_gate",
		ArtifactTarget:  "review",
		Executor:        "codex",
		DetailsJSON:     `{"objective":"review"}`,
	})
	if err != nil {
		t.Fatalf("CreateDelegation(review) error = %v", err)
	}
	for _, delegation := range []sqlite.Delegation{implementation, review} {
		if _, err := store.CreateDelegationArtifact(ctx, sqlite.CreateDelegationArtifactParams{
			DelegationID: delegation.ID,
			ArtifactType: "result",
			Summary:      delegation.DelegationKey + " complete",
			DetailsJSON:  `{"status":"completed","confidence":0.9,"evidence_refs":["verify"],"unresolved_risks":[],"proposed_next_actions":[],"proposed_memory_candidates":[]}`,
		}); err != nil {
			t.Fatalf("CreateDelegationArtifact(%s) error = %v", delegation.DelegationKey, err)
		}
	}

	view, err := projections.GetOrchestrationView(ctx, store.DB(), parentTask.Key)
	if err != nil {
		t.Fatalf("GetOrchestrationView() error = %v", err)
	}
	if view.PlanVersion != 2 {
		t.Fatalf("PlanVersion = %d, want 2", view.PlanVersion)
	}
	if view.DelegationCount != 2 || view.CompletedDelegationCount != 2 {
		t.Fatalf("delegation counts = %d/%d, want 2/2", view.CompletedDelegationCount, view.DelegationCount)
	}
	if view.ReviewerState != "received" || view.VerificationState != "received" || view.ShippingGate != "ready" {
		t.Fatalf("shipping gate = %s/%s/%s, want received/received/ready", view.ReviewerState, view.VerificationState, view.ShippingGate)
	}
}

func TestOrchestrationProjectionRequiresExactReviewerDelegation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openObservabilityStore(t)
	defer store.Close()

	workspace, project, initiative, companion := seedCompanionSwarmState(t, ctx, store)
	parentTask, err := store.CreateTask(ctx, sqlite.CreateTaskParams{
		ProjectID:     project.ID,
		Key:           "orchestration-plan-reviewable-work",
		Title:         "Reviewable work",
		ActionKey:     "orchestrate",
		Status:        "blocked",
		Scope:         "project",
		RequestedBy:   "operator",
		WorkspaceID:   &workspace.ID,
		InitiativeID:  &initiative.ID,
		CompanionID:   &companion.ID,
		WorkKind:      "orchestration_plan",
		ArtifactsJSON: `[{"type":"orchestration_plan","version":1}]`,
	})
	if err != nil {
		t.Fatalf("CreateTask(orchestration) error = %v", err)
	}

	implementation, err := store.CreateDelegation(ctx, sqlite.CreateDelegationParams{
		ParentTaskID:    parentTask.ID,
		ProjectID:       project.ID,
		Scope:           parentTask.Scope,
		DelegationKey:   "implementation-needs-review",
		Role:            "review-helper",
		ActionClass:     "mutation",
		ActionKey:       "implement-reviewable-work",
		MutationMode:    "isolated_worktree",
		Status:          "completed",
		ConvergenceMode: "review_gate",
		ArtifactTarget:  "branch",
		Executor:        "codex",
		DetailsJSON:     `{"objective":"implement"}`,
	})
	if err != nil {
		t.Fatalf("CreateDelegation(implementation) error = %v", err)
	}
	if _, err := store.CreateDelegation(ctx, sqlite.CreateDelegationParams{
		ParentTaskID:    parentTask.ID,
		ProjectID:       project.ID,
		Scope:           parentTask.Scope,
		DelegationKey:   "review",
		Role:            "final-reviewer",
		ActionClass:     "analysis",
		ActionKey:       "review",
		MutationMode:    "read_only",
		Status:          "queued",
		ConvergenceMode: "review_gate",
		ArtifactTarget:  "review",
		Executor:        "codex",
		DetailsJSON:     `{"objective":"review"}`,
	}); err != nil {
		t.Fatalf("CreateDelegation(review) error = %v", err)
	}
	if _, err := store.CreateDelegationArtifact(ctx, sqlite.CreateDelegationArtifactParams{
		DelegationID: implementation.ID,
		ArtifactType: "result",
		Summary:      "Implementation complete",
		DetailsJSON:  `{"status":"completed","confidence":0.9,"evidence_refs":["branch"],"unresolved_risks":[],"proposed_next_actions":[],"proposed_memory_candidates":[]}`,
	}); err != nil {
		t.Fatalf("CreateDelegationArtifact(implementation) error = %v", err)
	}

	view, err := projections.GetOrchestrationView(ctx, store.DB(), parentTask.Key)
	if err != nil {
		t.Fatalf("GetOrchestrationView() error = %v", err)
	}
	if view.ReviewerState != "missing" || view.VerificationState != "missing" || view.ShippingGate != "blocked" {
		t.Fatalf("shipping gate = %s/%s/%s, want missing/missing/blocked", view.ReviewerState, view.VerificationState, view.ShippingGate)
	}
	if view.DelegationCount != 2 || view.CompletedDelegationCount != 1 {
		t.Fatalf("delegation counts = %d/%d, want 1/2", view.CompletedDelegationCount, view.DelegationCount)
	}
}
