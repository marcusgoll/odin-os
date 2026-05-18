package commands

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"odin-os/internal/cli/scope"
	"odin-os/internal/core/projects"
	"odin-os/internal/registry"
	"odin-os/internal/runtime/jobs"
	"odin-os/internal/store/sqlite"
)

func TestRunWorkOrchestratePlanCreatesReviewablePlan(t *testing.T) {
	ctx := context.Background()
	store := openWorkCommandStore(t)
	defer store.Close()
	projectRegistry := commandProjectRegistry(t)

	var output strings.Builder
	err := RunWork(ctx, store, projectRegistry, registry.Snapshot{}, []string{"orchestrate", "plan", "--project", "alpha", "--objective", "Ship feature", "--json"}, &output)
	if err != nil {
		t.Fatalf("RunWork(orchestrate plan) error = %v", err)
	}

	var payload struct {
		TaskKey         string `json:"task_key"`
		PlanVersion     int    `json:"plan_version"`
		ApprovalState   string `json:"approval_state"`
		Blocked         bool   `json:"blocked"`
		AdmissionReason string `json:"admission_reason"`
	}
	if err := json.Unmarshal([]byte(output.String()), &payload); err != nil {
		t.Fatalf("decode output %q: %v", output.String(), err)
	}
	if payload.TaskKey != "orchestration-plan-ship-feature" {
		t.Fatalf("task_key = %q, want orchestration-plan-ship-feature", payload.TaskKey)
	}
	if payload.PlanVersion != 1 || payload.ApprovalState != "draft" {
		t.Fatalf("plan version/state = %d/%q, want 1/draft", payload.PlanVersion, payload.ApprovalState)
	}
	if !payload.Blocked || payload.AdmissionReason == "" {
		t.Fatalf("blocked/admission_reason = %t/%q, want blocked reviewable plan", payload.Blocked, payload.AdmissionReason)
	}
}

func TestRunWorkOrchestrateStatusReadsPlanArtifact(t *testing.T) {
	ctx := context.Background()
	store := openWorkCommandStore(t)
	defer store.Close()
	projectRegistry := commandProjectRegistry(t)

	var planOutput strings.Builder
	if err := RunWork(ctx, store, projectRegistry, registry.Snapshot{}, []string{"orchestrate", "plan", "--project", "alpha", "--objective", "Ship feature", "--json"}, &planOutput); err != nil {
		t.Fatalf("RunWork(orchestrate plan) error = %v", err)
	}

	var statusOutput strings.Builder
	err := RunWork(ctx, store, projectRegistry, registry.Snapshot{}, []string{"orchestrate", "status", "--task", "orchestration-plan-ship-feature", "--json"}, &statusOutput)
	if err != nil {
		t.Fatalf("RunWork(orchestrate status) error = %v", err)
	}

	var payload struct {
		TaskKey       string `json:"task_key"`
		Objective     string `json:"objective"`
		ProjectKey    string `json:"project_key"`
		PlanVersion   int    `json:"plan_version"`
		ChildRunCount int    `json:"child_run_count"`
	}
	if err := json.Unmarshal([]byte(statusOutput.String()), &payload); err != nil {
		t.Fatalf("decode output %q: %v", statusOutput.String(), err)
	}
	if payload.TaskKey != "orchestration-plan-ship-feature" || payload.Objective != "Ship feature" || payload.ProjectKey != "alpha" {
		t.Fatalf("status payload = %+v, want task/objective/project readback", payload)
	}
	if payload.PlanVersion != 1 {
		t.Fatalf("plan_version = %d, want 1", payload.PlanVersion)
	}
	if payload.ChildRunCount != 0 {
		t.Fatalf("child_run_count = %d, want no child execution from status", payload.ChildRunCount)
	}
}

func TestRunWorkOrchestrateRejectsMissingObjective(t *testing.T) {
	ctx := context.Background()
	store := openWorkCommandStore(t)
	defer store.Close()
	projectRegistry := commandProjectRegistry(t)

	var output strings.Builder
	err := RunWork(ctx, store, projectRegistry, registry.Snapshot{}, []string{"orchestrate", "plan", "--project", "alpha", "--json"}, &output)
	if err == nil {
		t.Fatalf("RunWork(orchestrate plan missing objective) error = nil output=%q, want fail-closed error", output.String())
	}
	if !strings.Contains(err.Error(), "objective is required") {
		t.Fatalf("error = %v, want missing objective", err)
	}
}

func TestRunWorkOrchestrateStartMaterializesDelegations(t *testing.T) {
	ctx := context.Background()
	store := openWorkCommandStore(t)
	defer store.Close()
	projectRegistry := commandProjectRegistry(t)

	plan := mustCreateApprovedWorkOrchestratePlan(t, ctx, store, projectRegistry, "Ship feature", "orchestration-plan-ship-feature")

	var output strings.Builder
	err := RunWork(ctx, store, projectRegistry, registry.Snapshot{}, []string{"orchestrate", "start", "--from-plan", plan.Task.Key, "--json"}, &output)
	if err != nil {
		t.Fatalf("RunWork(orchestrate start) error = %v", err)
	}

	var payload struct {
		ParentTaskKey        string `json:"parent_task_key"`
		ChildDelegationCount int    `json:"child_delegation_count"`
		ConvergenceMode      string `json:"convergence_mode"`
		BlockedReason        string `json:"blocked_reason"`
	}
	if err := json.Unmarshal([]byte(output.String()), &payload); err != nil {
		t.Fatalf("decode output %q: %v", output.String(), err)
	}
	if payload.ParentTaskKey != "orchestration-plan-ship-feature" {
		t.Fatalf("parent_task_key = %q, want orchestration-plan-ship-feature", payload.ParentTaskKey)
	}
	if payload.ChildDelegationCount != 3 {
		t.Fatalf("child_delegation_count = %d, want 3", payload.ChildDelegationCount)
	}
	if payload.ConvergenceMode != "review_gate" || payload.BlockedReason != "" {
		t.Fatalf("convergence/blocked = %q/%q, want review_gate/empty", payload.ConvergenceMode, payload.BlockedReason)
	}
}

func TestRunWorkOrchestrateStartReusesExistingMaterialization(t *testing.T) {
	ctx := context.Background()
	store := openWorkCommandStore(t)
	defer store.Close()
	projectRegistry := commandProjectRegistry(t)

	plan := mustCreateApprovedWorkOrchestratePlan(t, ctx, store, projectRegistry, "Ship feature", "orchestration-plan-ship-feature")

	var firstOutput strings.Builder
	if err := RunWork(ctx, store, projectRegistry, registry.Snapshot{}, []string{"orchestrate", "start", "--from-plan", plan.Task.Key, "--json"}, &firstOutput); err != nil {
		t.Fatalf("RunWork(orchestrate start first) error = %v", err)
	}
	firstDelegations, err := store.ListDelegations(ctx, sqlite.ListDelegationsParams{ParentTaskID: &plan.Task.ID})
	if err != nil {
		t.Fatalf("ListDelegations(first) error = %v", err)
	}
	if len(firstDelegations) != 3 {
		t.Fatalf("first delegation count = %d, want 3", len(firstDelegations))
	}

	var secondOutput strings.Builder
	if err := RunWork(ctx, store, projectRegistry, registry.Snapshot{}, []string{"orchestrate", "start", "--from-plan", plan.Task.Key, "--json"}, &secondOutput); err != nil {
		t.Fatalf("RunWork(orchestrate start second) error = %v", err)
	}
	secondDelegations, err := store.ListDelegations(ctx, sqlite.ListDelegationsParams{ParentTaskID: &plan.Task.ID})
	if err != nil {
		t.Fatalf("ListDelegations(second) error = %v", err)
	}
	if len(secondDelegations) != 3 {
		t.Fatalf("second delegation count = %d, want idempotent reuse of 3", len(secondDelegations))
	}

	var payload struct {
		ChildDelegationCount int    `json:"child_delegation_count"`
		ConvergenceMode      string `json:"convergence_mode"`
		BlockedReason        string `json:"blocked_reason"`
	}
	if err := json.Unmarshal([]byte(secondOutput.String()), &payload); err != nil {
		t.Fatalf("decode output %q: %v", secondOutput.String(), err)
	}
	if payload.ChildDelegationCount != 3 || payload.ConvergenceMode != "review_gate" || payload.BlockedReason != "" {
		t.Fatalf("second payload = %+v, want reused 3 review_gate unblocked", payload)
	}
	for i := range firstDelegations {
		if firstDelegations[i].ID != secondDelegations[i].ID {
			t.Fatalf("delegation IDs changed at index %d: first=%d second=%d", i, firstDelegations[i].ID, secondDelegations[i].ID)
		}
	}
}

func TestRunWorkOrchestrateStartRejectsUnapprovedPlan(t *testing.T) {
	ctx := context.Background()
	store := openWorkCommandStore(t)
	defer store.Close()
	projectRegistry := commandProjectRegistry(t)

	var planOutput strings.Builder
	if err := RunWork(ctx, store, projectRegistry, registry.Snapshot{}, []string{"orchestrate", "plan", "--project", "alpha", "--objective", "Ship feature", "--json"}, &planOutput); err != nil {
		t.Fatalf("RunWork(orchestrate plan) error = %v", err)
	}

	var output strings.Builder
	err := RunWork(ctx, store, projectRegistry, registry.Snapshot{}, []string{"orchestrate", "start", "--from-plan", "orchestration-plan-ship-feature", "--json"}, &output)
	if err == nil {
		t.Fatalf("RunWork(orchestrate start draft) error = nil output=%q, want approval rejection", output.String())
	}
	if !strings.Contains(err.Error(), "approval_required") {
		t.Fatalf("error = %v, want approval_required", err)
	}
}

func TestRunWorkOrchestratePlanRejectsStrayArgs(t *testing.T) {
	ctx := context.Background()
	store := openWorkCommandStore(t)
	defer store.Close()
	projectRegistry := commandProjectRegistry(t)

	var output strings.Builder
	err := RunWork(ctx, store, projectRegistry, registry.Snapshot{}, []string{"orchestrate", "plan", "--project", "alpha", "--objective", "Ship", "feature"}, &output)
	if err == nil {
		t.Fatalf("RunWork(orchestrate plan stray arg) error = nil output=%q, want fail-closed error", output.String())
	}
	if !strings.Contains(err.Error(), `unexpected work orchestrate argument: feature`) {
		t.Fatalf("error = %v, want stray argument rejection", err)
	}
}

func TestRunWorkOrchestrateStatusRejectsStrayArgs(t *testing.T) {
	ctx := context.Background()
	store := openWorkCommandStore(t)
	defer store.Close()
	projectRegistry := commandProjectRegistry(t)

	var output strings.Builder
	err := RunWork(ctx, store, projectRegistry, registry.Snapshot{}, []string{"orchestrate", "status", "--task", "foo", "extra"}, &output)
	if err == nil {
		t.Fatalf("RunWork(orchestrate status stray arg) error = nil output=%q, want fail-closed error", output.String())
	}
	if !strings.Contains(err.Error(), `unexpected work orchestrate argument: extra`) {
		t.Fatalf("error = %v, want stray argument rejection", err)
	}
}

func TestRunWorkOrchestrateStatusEmitsAdmissionReasonKeyWhenApproved(t *testing.T) {
	ctx := context.Background()
	store := openWorkCommandStore(t)
	defer store.Close()
	projectRegistry := commandProjectRegistry(t)

	created, err := jobs.Service{Store: store, Registry: projectRegistry}.CreateOrchestrationPlan(ctx, jobs.CreateOrchestrationPlanParams{
		Resolved: scope.Resolution{
			Kind:       scope.ScopeProject,
			ProjectKey: "alpha",
		},
		ProjectKey:           "alpha",
		Objective:            "Approved plan",
		AcceptanceCriteria:   defaultOrchestrationAcceptanceCriteria("Approved plan"),
		ChildSlices:          defaultOrchestrationChildSlices("Approved plan"),
		VerificationCommands: defaultOrchestrationVerificationCommands("alpha"),
		Reviewer:             defaultOrchestrationReviewer(),
		ApprovalState:        "approved",
		RequestedBy:          "operator",
		Key:                  "orchestration-plan-approved",
	})
	if err != nil {
		t.Fatalf("CreateOrchestrationPlan() error = %v", err)
	}

	var output strings.Builder
	err = RunWork(ctx, store, projectRegistry, registry.Snapshot{}, []string{"orchestrate", "status", "--task", created.Task.Key, "--json"}, &output)
	if err != nil {
		t.Fatalf("RunWork(orchestrate status approved) error = %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(output.String()), &payload); err != nil {
		t.Fatalf("decode output %q: %v", output.String(), err)
	}
	if _, ok := payload["admission_reason"]; !ok {
		t.Fatalf("payload = %s, want stable admission_reason key", output.String())
	}
	if payload["admission_reason"] != "" {
		t.Fatalf("admission_reason = %#v, want empty approved admission reason", payload["admission_reason"])
	}
}

func TestRunWorkOrchestrateStatusRejectsNonOrchestrationTask(t *testing.T) {
	ctx := context.Background()
	store := openWorkCommandStore(t)
	defer store.Close()
	projectRegistry := commandProjectRegistry(t)

	_, err := jobs.Service{Store: store, Registry: projectRegistry}.CreateTaskOnce(ctx, jobs.CreateTaskParams{
		Resolved: scope.Resolution{
			Kind:       scope.ScopeProject,
			ProjectKey: "alpha",
		},
		Title:       "Regular work",
		RequestedBy: "operator",
		Key:         "regular-work",
	})
	if err != nil {
		t.Fatalf("CreateTaskOnce() error = %v", err)
	}

	var output strings.Builder
	err = RunWork(ctx, store, projectRegistry, registry.Snapshot{}, []string{"orchestrate", "status", "--task", "regular-work", "--json"}, &output)
	if err == nil {
		t.Fatalf("RunWork(orchestrate status non-plan) error = nil output=%q, want fail-closed error", output.String())
	}
	if !strings.Contains(err.Error(), `task "regular-work" is not an orchestration plan`) {
		t.Fatalf("error = %v, want clear non-orchestration task rejection", err)
	}
}

func TestRunWorkOrchestrateRejectsMissingProject(t *testing.T) {
	ctx := context.Background()
	store := openWorkCommandStore(t)
	defer store.Close()
	projectRegistry := commandProjectRegistry(t)

	var output strings.Builder
	err := RunWork(ctx, store, projectRegistry, registry.Snapshot{}, []string{"orchestrate", "plan", "--objective", "Ship feature", "--json"}, &output)
	if err == nil {
		t.Fatalf("RunWork(orchestrate plan missing project) error = nil output=%q, want fail-closed error", output.String())
	}
	if !strings.Contains(err.Error(), "project is required") {
		t.Fatalf("error = %v, want missing project", err)
	}
}

func TestRunWorkOrchestrateStatusRejectsUnknownTask(t *testing.T) {
	ctx := context.Background()
	store := openWorkCommandStore(t)
	defer store.Close()
	projectRegistry := commandProjectRegistry(t)

	var output strings.Builder
	err := RunWork(ctx, store, projectRegistry, registry.Snapshot{}, []string{"orchestrate", "status", "--task", "missing-plan", "--json"}, &output)
	if err == nil {
		t.Fatalf("RunWork(orchestrate status unknown task) error = nil output=%q, want fail-closed error", output.String())
	}
	if !strings.Contains(err.Error(), `unknown orchestration plan task "missing-plan"`) {
		t.Fatalf("error = %v, want unknown task", err)
	}
}

func TestRunWorkOrchestrateRejectsUnknownSubcommand(t *testing.T) {
	ctx := context.Background()
	store := openWorkCommandStore(t)
	defer store.Close()
	projectRegistry := commandProjectRegistry(t)

	var output strings.Builder
	err := RunWork(ctx, store, projectRegistry, registry.Snapshot{}, []string{"orchestrate", "launch", "--json"}, &output)
	if err == nil {
		t.Fatalf("RunWork(orchestrate launch) error = nil output=%q, want fail-closed error", output.String())
	}
	if !strings.Contains(err.Error(), "unknown work orchestrate command: launch") {
		t.Fatalf("error = %v, want unknown subcommand", err)
	}
}

func mustCreateApprovedWorkOrchestratePlan(t *testing.T, ctx context.Context, store *sqlite.Store, projectRegistry projects.Registry, objective string, key string) jobs.OrchestrationPlan {
	t.Helper()

	service := jobs.Service{Store: store, Registry: projectRegistry}
	created, err := service.CreateOrchestrationPlan(ctx, jobs.CreateOrchestrationPlanParams{
		Resolved: scope.Resolution{
			Kind:       scope.ScopeProject,
			ProjectKey: "alpha",
		},
		ProjectKey:         "alpha",
		Objective:          objective,
		AcceptanceCriteria: defaultOrchestrationAcceptanceCriteria(objective),
		ChildSlices: []jobs.OrchestrationChildSlice{
			{
				ID:             "api",
				Title:          "Implement API",
				Objective:      "Implement API changes",
				WriteScopes:    []string{"internal/api"},
				Wave:           1,
				Budget:         jobs.OrchestrationChildBudget{MaxAttempts: 1},
				ExpectedOutput: "API evidence",
				ArtifactTarget: "internal/api",
			},
			{
				ID:             "cli",
				Title:          "Implement CLI",
				Objective:      "Implement CLI changes",
				WriteScopes:    []string{"internal/cli"},
				Wave:           1,
				Budget:         jobs.OrchestrationChildBudget{MaxAttempts: 1},
				ExpectedOutput: "CLI evidence",
				ArtifactTarget: "internal/cli",
			},
		},
		VerificationCommands: defaultOrchestrationVerificationCommands("alpha"),
		Reviewer:             defaultOrchestrationReviewer(),
		ApprovalState:        "approved",
		RequestedBy:          "operator",
		Key:                  key,
		ExecutionIntent:      "governance",
	})
	if err != nil {
		t.Fatalf("CreateOrchestrationPlan(approved) error = %v", err)
	}
	return created
}
