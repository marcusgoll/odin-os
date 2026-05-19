package supervision

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"odin-os/internal/runtime/jobs"
	"odin-os/internal/store/sqlite"
)

func TestMaterializeOrchestrationPlanCreatesChildDelegations(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openSupervisionStore(t)
	defer store.Close()

	_, parentTask, _, _ := mustCreateSwarmParentContext(t, ctx, store, `{"allow":["repo_read","branch_proposal"]}`, `{"mode":"initiative"}`, `{"swarm":{"max_children":4}}`)
	service := Service{Store: store, Jobs: jobs.Service{Store: store}}

	result, err := service.MaterializeOrchestrationPlan(ctx, OrchestrationPlanMaterializationParams{
		ParentTaskID: parentTask.ID,
		Artifact: jobs.OrchestrationPlanArtifact{
			Type:                 jobs.OrchestrationPlanArtifactType,
			Version:              1,
			Objective:            "Ship feature",
			ProjectKey:           "alpha",
			ApprovalState:        "approved",
			AcceptanceCriteria:   []string{"Feature is implemented"},
			VerificationCommands: []string{"go test ./..."},
			ChildSlices: []jobs.OrchestrationChildSlice{
				{
					ID:             "api",
					Title:          "Implement API",
					Objective:      "Implement API behavior",
					WriteScopes:    []string{"internal/api"},
					Wave:           1,
					Budget:         jobs.OrchestrationChildBudget{MaxAttempts: 1},
					ExpectedOutput: "API implementation evidence",
					ArtifactTarget: "internal/api",
					Executor:       "codex_headless",
				},
				{
					ID:             "ui",
					Title:          "Implement UI",
					Objective:      "Implement UI behavior",
					WriteScopes:    []string{"internal/ui"},
					Wave:           1,
					Budget:         jobs.OrchestrationChildBudget{MaxAttempts: 1},
					ExpectedOutput: "UI implementation evidence",
					ArtifactTarget: "internal/ui",
					Executor:       "codex_headless",
				},
			},
			Reviewer: jobs.OrchestrationReviewer{Role: "final-reviewer", Criteria: []string{"Validate feature"}},
		},
	})
	if err != nil {
		t.Fatalf("MaterializeOrchestrationPlan() error = %v", err)
	}

	if result.ChildDelegationCount != 3 {
		t.Fatalf("ChildDelegationCount = %d, want 3", result.ChildDelegationCount)
	}
	if result.ConvergenceMode != "review_gate" {
		t.Fatalf("ConvergenceMode = %q, want review_gate", result.ConvergenceMode)
	}
	if result.BlockedReason != "" {
		t.Fatalf("BlockedReason = %q, want empty", result.BlockedReason)
	}

	delegations, err := store.ListDelegations(ctx, sqlite.ListDelegationsParams{ParentTaskID: &parentTask.ID})
	if err != nil {
		t.Fatalf("ListDelegations() error = %v", err)
	}
	if len(delegations) != 3 {
		t.Fatalf("delegations len = %d, want 3", len(delegations))
	}
	if delegations[0].ActionClass != "mutation" || delegations[0].ActionKey != "implement" || delegations[0].Role != "executor" {
		t.Fatalf("executor delegation = %+v, want mutation implement executor", delegations[0])
	}
	if delegations[0].MutationMode != "isolated_worktree" || delegations[0].ArtifactTarget != "internal/api" || delegations[0].Executor != "codex_headless" {
		t.Fatalf("executor delegation materialization = %+v, want mutation mode/artifact target/executor", delegations[0])
	}
	if delegations[2].Role != "final-reviewer" || delegations[2].ActionClass != "analysis" || delegations[2].ActionKey != "review" {
		t.Fatalf("reviewer delegation = %+v, want final-reviewer analysis review", delegations[2])
	}
	if delegations[0].ConvergenceMode != "review_gate" || delegations[2].ConvergenceMode != "review_gate" {
		t.Fatalf("convergence modes = %q/%q, want review_gate", delegations[0].ConvergenceMode, delegations[2].ConvergenceMode)
	}

	var details map[string]any
	if err := json.Unmarshal([]byte(delegations[0].DetailsJSON), &details); err != nil {
		t.Fatalf("decode delegation details: %v", err)
	}
	if details["wave"] != float64(1) {
		t.Fatalf("details.wave = %#v, want 1", details["wave"])
	}
	writeScopes, ok := details["write_scopes"].([]any)
	if !ok || len(writeScopes) != 1 || writeScopes[0] != "internal/api" {
		t.Fatalf("details.write_scopes = %#v, want [internal/api]", details["write_scopes"])
	}
}

func TestMaterializeOrchestrationPlanPropagatesChildExecutionIntent(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openSupervisionStore(t)
	defer store.Close()

	_, parentTask, _, _ := mustCreateSwarmParentContext(t, ctx, store, `{"allow":["repo_read","branch_proposal"]}`, `{"mode":"initiative"}`, `{"swarm":{"max_children":4}}`)
	service := Service{Store: store, Jobs: jobs.Service{Store: store}}

	_, err := service.MaterializeOrchestrationPlan(ctx, OrchestrationPlanMaterializationParams{
		ParentTaskID: parentTask.ID,
		Artifact: approvedOrchestrationPlanArtifactWithSlices(
			jobs.OrchestrationChildSlice{
				ID:             "governance-change",
				Title:          "Update deployment policy",
				Objective:      "Update deployment policy",
				WriteScopes:    []string{"internal/policy"},
				Wave:           1,
				MutationMode:   "governance",
				Budget:         jobs.OrchestrationChildBudget{MaxAttempts: 1},
				ExpectedOutput: "Policy evidence",
			},
			jobs.OrchestrationChildSlice{
				ID:             "destructive-change",
				Title:          "Purge stale records",
				Objective:      "Purge stale records",
				WriteScopes:    []string{"internal/cleanup"},
				Wave:           2,
				MutationMode:   "destructive",
				Budget:         jobs.OrchestrationChildBudget{MaxAttempts: 1},
				ExpectedOutput: "Cleanup evidence",
			},
		),
	})
	if err != nil {
		t.Fatalf("MaterializeOrchestrationPlan() error = %v", err)
	}

	delegations, err := store.ListDelegations(ctx, sqlite.ListDelegationsParams{ParentTaskID: &parentTask.ID})
	if err != nil {
		t.Fatalf("ListDelegations() error = %v", err)
	}
	intentByDelegationKey := make(map[string]string, len(delegations))
	sourceByDelegationKey := make(map[string]string, len(delegations))
	for _, delegation := range delegations {
		if delegation.ChildTaskID == nil {
			t.Fatalf("delegation %q ChildTaskID = nil, want materialized child task", delegation.DelegationKey)
		}
		childTask, err := store.GetTask(ctx, *delegation.ChildTaskID)
		if err != nil {
			t.Fatalf("GetTask(child %d) error = %v", *delegation.ChildTaskID, err)
		}
		intentByDelegationKey[delegation.DelegationKey] = childTask.ExecutionIntent
		sourceByDelegationKey[delegation.DelegationKey] = childTask.ExecutionIntentSource
	}

	for delegationKey, wantIntent := range map[string]string{
		"governance-change":  "governance",
		"destructive-change": "destructive",
		"review":             "read_only",
	} {
		if intentByDelegationKey[delegationKey] != wantIntent {
			t.Fatalf("child task intent for %s = %q, want %q", delegationKey, intentByDelegationKey[delegationKey], wantIntent)
		}
		if sourceByDelegationKey[delegationKey] != "swarm_delegation" {
			t.Fatalf("child task intent source for %s = %q, want swarm_delegation", delegationKey, sourceByDelegationKey[delegationKey])
		}
	}
}

func TestMaterializeOrchestrationPlanBlocksOverlappingSameWaveWriteScopes(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openSupervisionStore(t)
	defer store.Close()

	_, parentTask, _, _ := mustCreateSwarmParentContext(t, ctx, store, `{"allow":["repo_read","branch_proposal"]}`, `{"mode":"initiative"}`, `{"swarm":{"max_children":4}}`)
	service := Service{Store: store, Jobs: jobs.Service{Store: store}}

	_, err := service.MaterializeOrchestrationPlan(ctx, OrchestrationPlanMaterializationParams{
		ParentTaskID: parentTask.ID,
		Artifact: approvedOrchestrationPlanArtifactWithSlices(
			jobs.OrchestrationChildSlice{
				ID:             "api-a",
				Title:          "API A",
				Objective:      "Change API A",
				WriteScopes:    []string{"internal/api"},
				Wave:           1,
				Budget:         jobs.OrchestrationChildBudget{MaxAttempts: 1},
				ExpectedOutput: "API A evidence",
			},
			jobs.OrchestrationChildSlice{
				ID:             "api-b",
				Title:          "API B",
				Objective:      "Change API B",
				WriteScopes:    []string{"internal/api/routes"},
				Wave:           1,
				Budget:         jobs.OrchestrationChildBudget{MaxAttempts: 1},
				ExpectedOutput: "API B evidence",
			},
		),
	})
	if err == nil {
		t.Fatal("MaterializeOrchestrationPlan() error = nil, want overlap rejection")
	}
	if !strings.Contains(err.Error(), "same-wave write scope overlap") {
		t.Fatalf("error = %v, want same-wave write scope overlap", err)
	}

	delegations, listErr := store.ListDelegations(ctx, sqlite.ListDelegationsParams{ParentTaskID: &parentTask.ID})
	if listErr != nil {
		t.Fatalf("ListDelegations() error = %v", listErr)
	}
	if len(delegations) != 0 {
		t.Fatalf("delegations len = %d, want no partial materialization", len(delegations))
	}
}

func TestMaterializeOrchestrationPlanRequiresApprovedPlan(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openSupervisionStore(t)
	defer store.Close()

	_, parentTask, _, _ := mustCreateSwarmParentContext(t, ctx, store, `{"allow":["repo_read","branch_proposal"]}`, `{"mode":"initiative"}`, `{"swarm":{"max_children":4}}`)
	service := Service{Store: store, Jobs: jobs.Service{Store: store}}

	_, err := service.MaterializeOrchestrationPlan(ctx, OrchestrationPlanMaterializationParams{
		ParentTaskID: parentTask.ID,
		Artifact: jobs.OrchestrationPlanArtifact{
			Type:                 jobs.OrchestrationPlanArtifactType,
			Version:              2,
			Objective:            "Ship feature",
			ProjectKey:           "alpha",
			ApprovalState:        "draft",
			AcceptanceCriteria:   []string{"Feature is implemented"},
			VerificationCommands: []string{"go test ./..."},
			ChildSlices:          []jobs.OrchestrationChildSlice{independentOrchestrationChildSlice("docs", "docs/feature")},
			Reviewer:             jobs.OrchestrationReviewer{Role: "final-reviewer", Criteria: []string{"Validate feature"}},
		},
	})
	if !errors.Is(err, ErrOrchestrationPlanApprovalRequired) {
		t.Fatalf("MaterializeOrchestrationPlan() error = %v, want %v", err, ErrOrchestrationPlanApprovalRequired)
	}

	delegations, listErr := store.ListDelegations(ctx, sqlite.ListDelegationsParams{ParentTaskID: &parentTask.ID})
	if listErr != nil {
		t.Fatalf("ListDelegations() error = %v", listErr)
	}
	if len(delegations) != 0 {
		t.Fatalf("delegations len = %d, want no materialization for unapproved plan", len(delegations))
	}
}

func TestMaterializeOrchestrationPlanConcurrentDoubleSubmitReusesSingleMaterialization(t *testing.T) {
	ctx := context.Background()
	store := openSupervisionStore(t)
	defer store.Close()

	_, parentTask, _, _ := mustCreateSwarmParentContext(t, ctx, store, `{"allow":["repo_read","branch_proposal"]}`, `{"mode":"initiative"}`, `{"swarm":{"max_children":4}}`)
	service := Service{Store: store, Jobs: jobs.Service{Store: store}}
	artifact := approvedOrchestrationPlanArtifactWithSlices(
		independentOrchestrationChildSlice("api", "internal/api"),
		independentOrchestrationChildSlice("ui", "internal/ui"),
	)

	const workers = 8
	start := make(chan struct{})
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			result, err := service.MaterializeOrchestrationPlan(ctx, OrchestrationPlanMaterializationParams{
				ParentTaskID: parentTask.ID,
				Artifact:     artifact,
			})
			if err != nil {
				errs <- err
				return
			}
			if result.ChildDelegationCount != 3 {
				errs <- errors.New("unexpected child delegation count")
			}
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent MaterializeOrchestrationPlan error = %v", err)
		}
	}

	delegations, err := store.ListDelegations(ctx, sqlite.ListDelegationsParams{ParentTaskID: &parentTask.ID})
	if err != nil {
		t.Fatalf("ListDelegations() error = %v", err)
	}
	if len(delegations) != 3 {
		t.Fatalf("delegations len = %d, want exactly 3 after concurrent double submit", len(delegations))
	}

	childTaskIDs := make(map[int64]struct{}, len(delegations))
	for _, delegation := range delegations {
		if delegation.ChildTaskID == nil {
			t.Fatalf("delegation %q ChildTaskID = nil, want materialized child task", delegation.DelegationKey)
		}
		childTaskIDs[*delegation.ChildTaskID] = struct{}{}
	}
	if len(childTaskIDs) != 3 {
		t.Fatalf("child task ids len = %d, want 3 unique child tasks", len(childTaskIDs))
	}
}

func approvedOrchestrationPlanArtifactWithSlices(slices ...jobs.OrchestrationChildSlice) jobs.OrchestrationPlanArtifact {
	return jobs.OrchestrationPlanArtifact{
		Type:                 jobs.OrchestrationPlanArtifactType,
		Version:              1,
		Objective:            "Ship feature",
		ProjectKey:           "alpha",
		ApprovalState:        "approved",
		AcceptanceCriteria:   []string{"Feature is implemented"},
		VerificationCommands: []string{"go test ./..."},
		ChildSlices:          slices,
		Reviewer:             jobs.OrchestrationReviewer{Role: "final-reviewer", Criteria: []string{"Validate feature"}},
	}
}

func independentOrchestrationChildSlice(id string, writeScope string) jobs.OrchestrationChildSlice {
	return jobs.OrchestrationChildSlice{
		ID:             id,
		Title:          "Implement " + id,
		Objective:      "Implement " + id,
		WriteScopes:    []string{writeScope},
		Wave:           1,
		Budget:         jobs.OrchestrationChildBudget{MaxAttempts: 1},
		ExpectedOutput: "Evidence for " + id,
	}
}
