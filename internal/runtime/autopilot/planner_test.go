package autopilot

import (
	"context"
	"testing"
)

func TestPlannerCreatesDirectWorkPlan(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	p := &Planner{}
	artifact, err := p.Plan(ctx, "build auth API", "odin-core")
	if err != nil {
		t.Fatalf("Plan error: %v", err)
	}
	if artifact.Plan.Strategy != "direct_work" {
		t.Fatalf("strategy = %q, want direct_work", artifact.Plan.Strategy)
	}
	foundObjective := false
	foundVerify := false
	for _, s := range artifact.Plan.Slices {
		if s == "build auth API" {
			foundObjective = true
		}
		if s == "verify build auth API" {
			foundVerify = true
		}
	}
	if !foundObjective {
		t.Fatal("missing objective slice")
	}
	if !foundVerify {
		t.Fatal("missing verify slice")
	}
	if len(artifact.Plan.VerificationCommands) != 1 || artifact.Plan.VerificationCommands[0] != "echo verify" {
		t.Fatalf("verification = %v, want [echo verify]", artifact.Plan.VerificationCommands)
	}
}

func TestPlannerHandlesResearchObjective(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	p := &Planner{}
	artifact, err := p.Plan(ctx, "research Go 1.25", "odin-core")
	if err != nil {
		t.Fatalf("Plan error: %v", err)
	}
	if len(artifact.Plan.Slices) != 1 {
		t.Fatalf("slices = %d, want 1", len(artifact.Plan.Slices))
	}
	if artifact.Plan.Slices[0] != "research Go 1.25" {
		t.Fatalf("slice = %q, want research Go 1.25", artifact.Plan.Slices[0])
	}
	if len(artifact.Plan.VerificationCommands) != 1 {
		t.Fatalf("verification = %d, want 1", len(artifact.Plan.VerificationCommands))
	}
	if artifact.Plan.VerificationCommands[0] != "echo verify" {
		t.Fatalf("verification = %q, want echo verify", artifact.Plan.VerificationCommands[0])
	}
}

func TestPlannerGeneratesPlanHash(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	p := &Planner{}
	artifact, err := p.Plan(ctx, "build auth API", "odin-core")
	if err != nil {
		t.Fatalf("Plan error: %v", err)
	}
	hash, err := PlanHash(artifact.Plan)
	if err != nil {
		t.Fatalf("PlanHash error: %v", err)
	}
	if hash == "" {
		t.Fatal("expected non-empty hash")
	}
}
