package autopilot

import (
	"context"
	"fmt"
)

// RePlanner generates revised plans on failure.
type RePlanner struct {
	Planner *Planner
}

// Replan creates a new plan, increments the replan count, and checks for infinite loops.
func (r *RePlanner) Replan(ctx context.Context, artifact AutonomousGoalArtifact, failureReason string) (AutonomousGoalArtifact, error) {
	if artifact.ReplanCount >= artifact.MaxReplan {
		return artifact, fmt.Errorf("max re-plan count reached")
	}
	currentHash, err := PlanHash(artifact.Plan)
	if err != nil {
		return artifact, fmt.Errorf("hash current plan: %w", err)
	}
	previousHashes := append(artifact.PreviousPlanHashes, currentHash)

	// Feed replan context into the objective so the Planner generates a different plan.
	objective := fmt.Sprintf("%s [replan-%d]", artifact.Objective, artifact.ReplanCount+1)
	newArtifact, err := r.Planner.Plan(ctx, objective, artifact.ProjectKey)
	if err != nil {
		return artifact, err
	}
	// Preserve the original objective and security review in the artifact.
	newArtifact.Objective = artifact.Objective
	newArtifact.SecurityReview = artifact.SecurityReview
	newArtifact.ReplanCount = artifact.ReplanCount + 1
	newArtifact.MaxReplan = artifact.MaxReplan
	newArtifact.PreviousPlanHashes = previousHashes

	newHash, err := PlanHash(newArtifact.Plan)
	if err != nil {
		return artifact, fmt.Errorf("hash new plan: %w", err)
	}
	for _, prev := range previousHashes {
		if prev == newHash {
			newArtifact.TerminalReason = "infinite_loop"
			return newArtifact, fmt.Errorf("infinite loop detected")
		}
	}
	return newArtifact, nil
}
