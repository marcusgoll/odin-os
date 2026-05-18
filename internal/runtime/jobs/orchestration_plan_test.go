package jobs

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"odin-os/internal/cli/scope"
	"odin-os/internal/store/sqlite"
)

func TestCreateOrchestrationPlanStoresParentWorkItemArtifact(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openJobStore(t)
	defer store.Close()

	service := Service{
		Store:    store,
		Registry: writeRegistry(t),
		Now: func() time.Time {
			return time.Date(2026, 5, 18, 12, 0, 0, 0, time.UTC)
		},
	}

	plan, err := service.CreateOrchestrationPlan(ctx, validOrchestrationPlanParams())
	if err != nil {
		t.Fatalf("CreateOrchestrationPlan() error = %v", err)
	}

	if plan.Task.WorkKind != OrchestrationPlanWorkKind {
		t.Fatalf("WorkKind = %q, want %s", plan.Task.WorkKind, OrchestrationPlanWorkKind)
	}
	if plan.Artifact.Type != OrchestrationPlanArtifactType || plan.Artifact.Version != 1 {
		t.Fatalf("plan artifact = %+v, want orchestration_plan version 1", plan.Artifact)
	}
	if plan.Artifact.Objective != "Ship multi-agent orchestration" {
		t.Fatalf("Objective = %q, want original objective", plan.Artifact.Objective)
	}
	if plan.Artifact.ProjectKey != "alpha" {
		t.Fatalf("ProjectKey = %q, want alpha", plan.Artifact.ProjectKey)
	}
	if len(plan.Artifact.AcceptanceCriteria) != 2 {
		t.Fatalf("AcceptanceCriteria = %+v, want two entries", plan.Artifact.AcceptanceCriteria)
	}
	if len(plan.Artifact.ChildSlices) != 2 {
		t.Fatalf("ChildSlices = %+v, want two child slices", plan.Artifact.ChildSlices)
	}
	if got := plan.Artifact.ChildSlices[0].WriteScopes; len(got) != 1 || got[0] != "internal/runtime/jobs/orchestration_plan.go" {
		t.Fatalf("child write scopes = %+v, want jobs orchestration plan file", got)
	}
	if plan.Artifact.ChildSlices[0].Wave != 1 || plan.Artifact.ChildSlices[1].Wave != 1 {
		t.Fatalf("child waves = %+v, want same non-overlapping wave", plan.Artifact.ChildSlices)
	}
	if len(plan.Artifact.VerificationCommands) != 1 {
		t.Fatalf("VerificationCommands = %+v, want one command", plan.Artifact.VerificationCommands)
	}
	if plan.Artifact.Reviewer.Role != "final-reviewer" || len(plan.Artifact.Reviewer.Criteria) != 1 {
		t.Fatalf("Reviewer = %+v, want reviewer criteria", plan.Artifact.Reviewer)
	}
	if plan.Artifact.ApprovalState != "draft" {
		t.Fatalf("ApprovalState = %q, want draft", plan.Artifact.ApprovalState)
	}
	if plan.Artifact.CreatedAt != "2026-05-18T12:00:00Z" {
		t.Fatalf("CreatedAt = %q, want service clock timestamp", plan.Artifact.CreatedAt)
	}

	var persisted []OrchestrationPlanArtifact
	if err := json.Unmarshal([]byte(plan.Task.ArtifactsJSON), &persisted); err != nil {
		t.Fatalf("json.Unmarshal(task.ArtifactsJSON) error = %v\n%s", err, plan.Task.ArtifactsJSON)
	}
	if len(persisted) != 1 || persisted[0].Type != OrchestrationPlanArtifactType || persisted[0].Version != 1 {
		t.Fatalf("persisted artifacts = %+v, want one orchestration plan v1", persisted)
	}

	loaded, err := service.LoadOrchestrationPlan(ctx, plan.Task.ID)
	if err != nil {
		t.Fatalf("LoadOrchestrationPlan() error = %v", err)
	}
	if loaded.Artifact.Version != 1 || len(loaded.Artifacts) != 1 {
		t.Fatalf("loaded plan = %+v, artifacts=%+v; want latest v1 and one version", loaded.Artifact, loaded.Artifacts)
	}
}

func TestCreateOrchestrationPlanRejectsMissingReviewerAndVerification(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openJobStore(t)
	defer store.Close()

	service := Service{Store: store, Registry: writeRegistry(t)}

	params := validOrchestrationPlanParams()
	params.VerificationCommands = nil
	params.Reviewer = OrchestrationReviewer{}

	_, err := service.CreateOrchestrationPlan(ctx, params)
	if err == nil {
		t.Fatal("CreateOrchestrationPlan() error = nil, want fail-closed validation")
	}
	if !strings.Contains(err.Error(), "reviewer") || !strings.Contains(err.Error(), "verification") {
		t.Fatalf("CreateOrchestrationPlan() error = %q, want reviewer and verification failures", err)
	}
}

func TestCreateOrchestrationPlanRejectsOverlappingSameWaveWriteScopes(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openJobStore(t)
	defer store.Close()

	service := Service{Store: store, Registry: writeRegistry(t)}

	params := validOrchestrationPlanParams()
	params.ChildSlices[1].WriteScopes = []string{"internal/runtime/jobs"}

	_, err := service.CreateOrchestrationPlan(ctx, params)
	if err == nil {
		t.Fatal("CreateOrchestrationPlan() error = nil, want same-wave write-scope rejection")
	}
	if !strings.Contains(err.Error(), "write scope") {
		t.Fatalf("CreateOrchestrationPlan() error = %q, want write scope rejection", err)
	}
}

func TestCreateOrchestrationPlanAllowsCrossWaveOverlappingWriteScopes(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openJobStore(t)
	defer store.Close()

	service := Service{Store: store, Registry: writeRegistry(t)}

	params := validOrchestrationPlanParams()
	params.ChildSlices[1].Wave = 2
	params.ChildSlices[1].WriteScopes = []string{"internal/runtime/jobs"}

	if _, err := service.CreateOrchestrationPlan(ctx, params); err != nil {
		t.Fatalf("CreateOrchestrationPlan() error = %v, want cross-wave overlap allowed", err)
	}
}

func TestCreateOrchestrationPlanRejectsMissingChildBudget(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openJobStore(t)
	defer store.Close()

	service := Service{Store: store, Registry: writeRegistry(t)}

	params := validOrchestrationPlanParams()
	params.ChildSlices[0].Budget = OrchestrationChildBudget{}

	_, err := service.CreateOrchestrationPlan(ctx, params)
	if err == nil {
		t.Fatal("CreateOrchestrationPlan() error = nil, want missing child budget rejection")
	}
	if !strings.Contains(err.Error(), "child budget") {
		t.Fatalf("CreateOrchestrationPlan() error = %q, want child budget rejection", err)
	}
}

func TestCreateOrchestrationPlanRejectsUnsafeWriteScopes(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openJobStore(t)
	defer store.Close()

	service := Service{Store: store, Registry: writeRegistry(t)}

	for _, writeScope := range []string{"/tmp/odin-plan.go", "../odin-plan.go", "./..", ".", "internal/../go.mod"} {
		t.Run(writeScope, func(t *testing.T) {
			params := validOrchestrationPlanParams()
			params.ChildSlices[0].WriteScopes = []string{writeScope}

			_, err := service.CreateOrchestrationPlan(ctx, params)
			if err == nil {
				t.Fatalf("CreateOrchestrationPlan() error = nil, want unsafe write scope %q rejected", writeScope)
			}
			if !strings.Contains(err.Error(), "repo-relative") {
				t.Fatalf("CreateOrchestrationPlan() error = %q, want repo-relative write scope rejection", err)
			}
		})
	}
}

func TestUpdateOrchestrationPlanAppendsNewVersion(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openJobStore(t)
	defer store.Close()

	service := Service{
		Store:    store,
		Registry: writeRegistry(t),
		Now: func() time.Time {
			return time.Date(2026, 5, 18, 12, 0, 0, 0, time.UTC)
		},
	}

	created, err := service.CreateOrchestrationPlan(ctx, validOrchestrationPlanParams())
	if err != nil {
		t.Fatalf("CreateOrchestrationPlan() error = %v", err)
	}

	service.Now = func() time.Time {
		return time.Date(2026, 5, 18, 13, 0, 0, 0, time.UTC)
	}
	update := validOrchestrationPlanParams()
	update.Objective = "Ship multi-agent orchestration with CLI readback"
	update.AcceptanceCriteria = append(update.AcceptanceCriteria, "Status reads back plan versions")

	updated, err := service.UpdateOrchestrationPlan(ctx, created.Task.ID, update)
	if err != nil {
		t.Fatalf("UpdateOrchestrationPlan() error = %v", err)
	}
	if updated.Task.ID != created.Task.ID {
		t.Fatalf("updated task ID = %d, want original %d", updated.Task.ID, created.Task.ID)
	}
	if updated.Artifact.Version != 2 {
		t.Fatalf("updated artifact version = %d, want 2", updated.Artifact.Version)
	}

	loaded, err := service.LoadOrchestrationPlan(ctx, created.Task.ID)
	if err != nil {
		t.Fatalf("LoadOrchestrationPlan() error = %v", err)
	}
	if loaded.Artifact.Version != 2 || len(loaded.Artifacts) != 2 {
		t.Fatalf("loaded plan version/artifacts = %d/%d, want 2/2", loaded.Artifact.Version, len(loaded.Artifacts))
	}
	if loaded.Artifacts[0].Version != 1 || loaded.Artifacts[0].Objective != "Ship multi-agent orchestration" {
		t.Fatalf("first artifact = %+v, want immutable original version", loaded.Artifacts[0])
	}
	if loaded.Artifacts[1].Version != 2 || loaded.Artifacts[1].Objective != update.Objective {
		t.Fatalf("second artifact = %+v, want appended updated version", loaded.Artifacts[1])
	}
}

func TestUpdateOrchestrationPlanPreservesMixedNonPlanArtifacts(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openJobStore(t)
	defer store.Close()

	service := Service{
		Store:    store,
		Registry: writeRegistry(t),
		Now: func() time.Time {
			return time.Date(2026, 5, 18, 12, 0, 0, 0, time.UTC)
		},
	}

	created, err := service.CreateOrchestrationPlan(ctx, validOrchestrationPlanParams())
	if err != nil {
		t.Fatalf("CreateOrchestrationPlan() error = %v", err)
	}

	var createdArtifacts []json.RawMessage
	if err := json.Unmarshal([]byte(created.Task.ArtifactsJSON), &createdArtifacts); err != nil {
		t.Fatalf("json.Unmarshal(created artifacts) error = %v", err)
	}
	mixedArtifacts := append([]json.RawMessage{
		json.RawMessage(`"runs/artifacts/run-service.json"`),
		json.RawMessage(`{"type":"execution_note","summary":"preserve me"}`),
	}, createdArtifacts...)
	mixedJSON, err := json.Marshal(mixedArtifacts)
	if err != nil {
		t.Fatalf("json.Marshal(mixed artifacts) error = %v", err)
	}
	seeded, err := store.UpdateTaskStatus(ctx, sqlite.UpdateTaskStatusParams{
		TaskID:         created.Task.ID,
		Status:         created.Task.Status,
		Summary:        created.Task.Summary,
		TerminalReason: created.Task.TerminalReason,
		ArtifactsJSON:  string(mixedJSON),
	})
	if err != nil {
		t.Fatalf("UpdateTaskStatus(seed mixed artifacts) error = %v", err)
	}

	service.Now = func() time.Time {
		return time.Date(2026, 5, 18, 13, 0, 0, 0, time.UTC)
	}
	update := validOrchestrationPlanParams()
	update.Objective = "Ship multi-agent orchestration with preserved artifacts"

	updated, err := service.UpdateOrchestrationPlan(ctx, seeded.ID, update)
	if err != nil {
		t.Fatalf("UpdateOrchestrationPlan() error = %v", err)
	}

	var rawArtifacts []json.RawMessage
	if err := json.Unmarshal([]byte(updated.Task.ArtifactsJSON), &rawArtifacts); err != nil {
		t.Fatalf("json.Unmarshal(updated artifacts) error = %v\n%s", err, updated.Task.ArtifactsJSON)
	}
	if len(rawArtifacts) != 4 {
		t.Fatalf("updated artifacts length = %d, want 4; %s", len(rawArtifacts), updated.Task.ArtifactsJSON)
	}
	var stringRef string
	if err := json.Unmarshal(rawArtifacts[0], &stringRef); err != nil || stringRef != "runs/artifacts/run-service.json" {
		t.Fatalf("first artifact = %s, want preserved string ref", rawArtifacts[0])
	}
	var note struct {
		Type    string `json:"type"`
		Summary string `json:"summary"`
	}
	if err := json.Unmarshal(rawArtifacts[1], &note); err != nil || note.Type != "execution_note" || note.Summary != "preserve me" {
		t.Fatalf("second artifact = %s, want preserved non-plan object", rawArtifacts[1])
	}

	loaded, err := service.LoadOrchestrationPlan(ctx, updated.Task.ID)
	if err != nil {
		t.Fatalf("LoadOrchestrationPlan() error = %v", err)
	}
	if loaded.Artifact.Version != 2 || len(loaded.Artifacts) != 2 {
		t.Fatalf("loaded plan version/artifacts = %d/%d, want 2/2", loaded.Artifact.Version, len(loaded.Artifacts))
	}
}

func TestUpdateOrchestrationPlanToleratesStringRefArtifacts(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openJobStore(t)
	defer store.Close()

	service := Service{Store: store, Registry: writeRegistry(t)}

	created, err := service.CreateOrchestrationPlan(ctx, validOrchestrationPlanParams())
	if err != nil {
		t.Fatalf("CreateOrchestrationPlan() error = %v", err)
	}
	var createdArtifacts []json.RawMessage
	if err := json.Unmarshal([]byte(created.Task.ArtifactsJSON), &createdArtifacts); err != nil {
		t.Fatalf("json.Unmarshal(created artifacts) error = %v", err)
	}
	mixedArtifacts := append([]json.RawMessage{
		json.RawMessage(`"runs/artifacts/run-service.json"`),
		json.RawMessage(`17`),
		json.RawMessage(`{"type":"other_artifact","value":true}`),
	}, createdArtifacts...)
	mixedJSON, err := json.Marshal(mixedArtifacts)
	if err != nil {
		t.Fatalf("json.Marshal(mixed artifacts) error = %v", err)
	}
	seeded, err := store.UpdateTaskStatus(ctx, sqlite.UpdateTaskStatusParams{
		TaskID:         created.Task.ID,
		Status:         created.Task.Status,
		Summary:        created.Task.Summary,
		TerminalReason: created.Task.TerminalReason,
		ArtifactsJSON:  string(mixedJSON),
	})
	if err != nil {
		t.Fatalf("UpdateTaskStatus(seed mixed artifacts) error = %v", err)
	}

	loaded, err := service.LoadOrchestrationPlan(ctx, seeded.ID)
	if err != nil {
		t.Fatalf("LoadOrchestrationPlan() error = %v, want string refs and non-plan artifacts skipped", err)
	}
	if loaded.Artifact.Version != 1 || len(loaded.Artifacts) != 1 {
		t.Fatalf("loaded plan version/artifacts = %d/%d, want 1/1", loaded.Artifact.Version, len(loaded.Artifacts))
	}
}

func validOrchestrationPlanParams() CreateOrchestrationPlanParams {
	return CreateOrchestrationPlanParams{
		Resolved: scope.Resolution{
			Kind:       scope.ScopeProject,
			ProjectKey: "alpha",
		},
		Objective:          "Ship multi-agent orchestration",
		ProjectKey:         "alpha",
		AcceptanceCriteria: []string{"Parent work item persists the plan", "Reviewer blocks shipping readiness"},
		ChildSlices: []OrchestrationChildSlice{
			{
				ID:             "jobs-artifact",
				Title:          "Persist orchestration artifact",
				Objective:      "Create the durable plan artifact shape",
				WriteScopes:    []string{"internal/runtime/jobs/orchestration_plan.go"},
				Wave:           1,
				Budget:         OrchestrationChildBudget{MaxAttempts: 1},
				ExpectedOutput: "Jobs service methods and tests",
			},
			{
				ID:             "jobs-tests",
				Title:          "Cover orchestration validation",
				Objective:      "Prove fail-closed plan validation",
				WriteScopes:    []string{"internal/runtime/jobs/orchestration_plan_test.go"},
				Wave:           1,
				Budget:         OrchestrationChildBudget{MaxAttempts: 1},
				ExpectedOutput: "Validation coverage",
			},
		},
		VerificationCommands: []string{"go test ./internal/runtime/jobs -run 'Test(Create|Update)OrchestrationPlan' -count=1"},
		Reviewer: OrchestrationReviewer{
			Role:     "final-reviewer",
			Criteria: []string{"Confirm requirements and verification evidence before shipping"},
		},
		ApprovalState: "draft",
		RequestedBy:   "operator",
		Key:           "orchestration-plan-multi-agent",
	}
}
