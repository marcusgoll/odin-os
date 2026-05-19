package autopilot

import (
	"encoding/json"
	"testing"
)

func TestGoalTransitionAllowsValidPaths(t *testing.T) {
	t.Parallel()
	cases := []struct {
		from GoalState
		to   GoalState
	}{
		{GoalQueued, GoalPlanning},
		{GoalPlanning, GoalPlanReview},
		{GoalPlanReview, GoalRunning},
		{GoalPlanReview, GoalReplanning},
		{GoalRunning, GoalMonitoring},
		{GoalMonitoring, GoalCompleted},
		{GoalMonitoring, GoalReplanning},
		{GoalReplanning, GoalPlanReview},
		{GoalReplanning, GoalFailed},
	}
	for _, c := range cases {
		t.Run(string(c.from)+"_"+string(c.to), func(t *testing.T) {
			if err := Transition(c.from, c.to); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestGoalTransitionRejectsInvalidPaths(t *testing.T) {
	t.Parallel()
	cases := []struct {
		from GoalState
		to   GoalState
	}{
		{GoalRunning, GoalCompleted},
		{GoalMonitoring, GoalRunning},
		{GoalFailed, GoalCompleted},
	}
	for _, c := range cases {
		t.Run(string(c.from)+"_"+string(c.to), func(t *testing.T) {
			if err := Transition(c.from, c.to); err == nil {
				t.Fatal("expected error, got nil")
			}
		})
	}
}

func TestTransitionAllowsAbortFromAnyState(t *testing.T) {
	t.Parallel()
	states := []GoalState{GoalQueued, GoalPlanning, GoalPlanReview, GoalRunning, GoalMonitoring, GoalReplanning, GoalCompleted, GoalFailed, GoalAborted}
	for _, s := range states {
		t.Run(string(s), func(t *testing.T) {
			if err := Transition(s, GoalAborted); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestTransitionRejectsUnknownStates(t *testing.T) {
	t.Parallel()
	if err := Transition("foo", "bar"); err == nil {
		t.Fatal("expected error for unknown states")
	}
}

func TestPlanHashComputesSHA256(t *testing.T) {
	t.Parallel()
	plan := GoalPlan{Strategy: "direct_work", Slices: []string{"a"}}
	h1, err := PlanHash(plan)
	if err != nil {
		t.Fatalf("PlanHash error: %v", err)
	}
	h2, err := PlanHash(plan)
	if err != nil {
		t.Fatalf("PlanHash error: %v", err)
	}
	if h1 != h2 {
		t.Fatalf("hashes differ for same plan: %q vs %q", h1, h2)
	}
}

func TestPlanHashEmptyGoalPlan(t *testing.T) {
	t.Parallel()
	_, err := PlanHash(GoalPlan{})
	if err != nil {
		t.Fatalf("PlanHash(empty) error: %v", err)
	}
}

func TestAutonomousGoalArtifactJSONRoundTrip(t *testing.T) {
	t.Parallel()
	artifact := AutonomousGoalArtifact{
		Type:       "autonomous_goal",
		Version:    1,
		Objective:  "build auth API",
		ProjectKey: "odin-core",
		Plan: GoalPlan{
			Strategy:             "direct_work",
			Slices:               []string{"slice1"},
			VerificationCommands: []string{"go test ./..."},
		},
		ReplanCount: 0,
		MaxReplan:   3,
		SecurityReview: SecurityReviewResult{
			Status:               "approved",
			Risks:                []string{},
			ReviewerDelegationID: 42,
		},
		ChildWorkItems:     []string{"task-a"},
		TerminalReason:     "",
		PreviousPlanHashes: []string{},
	}
	b, err := json.Marshal(artifact)
	if err != nil {
		t.Fatalf("marshal error: %v", err)
	}
	var decoded AutonomousGoalArtifact
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}
	if decoded.Type != artifact.Type || decoded.Objective != artifact.Objective || decoded.ProjectKey != artifact.ProjectKey {
		t.Fatalf("decoded mismatch: %+v", decoded)
	}
	if decoded.SecurityReview.Status != artifact.SecurityReview.Status || decoded.SecurityReview.ReviewerDelegationID != artifact.SecurityReview.ReviewerDelegationID {
		t.Fatalf("security review mismatch: %+v", decoded.SecurityReview)
	}
}

func TestGuardrailDetectsDestructiveCommand(t *testing.T) {
	t.Parallel()
	artifact := AutonomousGoalArtifact{
		Plan: GoalPlan{
			VerificationCommands: []string{"rm -rf /prod"},
		},
	}
	abort, reason := DetectGuardrails(artifact)
	if !abort || reason != "destructive_command_detected" {
		t.Fatalf("expected destructive_command_detected, got abort=%v reason=%q", abort, reason)
	}
}

func TestGuardrailDetectsCredentialInArtifact(t *testing.T) {
	t.Parallel()
	artifact := AutonomousGoalArtifact{
		Plan: GoalPlan{
			Slices: []string{"AKIAIOSFODNN7EXAMPLE"},
		},
	}
	abort, reason := DetectGuardrails(artifact)
	if !abort || reason != "credential_exposure_detected" {
		t.Fatalf("expected credential_exposure_detected, got abort=%v reason=%q", abort, reason)
	}
}

func TestGuardrailDetectsInfiniteLoop(t *testing.T) {
	t.Parallel()
	plan := GoalPlan{Strategy: "direct_work", Slices: []string{"a"}}
	hash, err := PlanHash(plan)
	if err != nil {
		t.Fatalf("PlanHash error: %v", err)
	}
	artifact := AutonomousGoalArtifact{
		Plan:               plan,
		PreviousPlanHashes: []string{hash},
	}
	abort, reason := DetectGuardrails(artifact)
	if !abort || reason != "infinite_loop" {
		t.Fatalf("expected infinite_loop, got abort=%v reason=%q", abort, reason)
	}
}

func TestGuardrailPassesCleanArtifact(t *testing.T) {
	t.Parallel()
	artifact := AutonomousGoalArtifact{
		Objective: "research Go 1.25",
		Plan: GoalPlan{
			Strategy:             "direct_work",
			Slices:               []string{"read docs"},
			VerificationCommands: []string{"echo done"},
		},
	}
	abort, reason := DetectGuardrails(artifact)
	if abort || reason != "" {
		t.Fatalf("expected no guardrail, got abort=%v reason=%q", abort, reason)
	}
}
