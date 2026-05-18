package commands

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"odin-os/internal/cli/scope"
	"odin-os/internal/registry"
	"odin-os/internal/runtime/jobs"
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
