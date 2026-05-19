package autopilot

import (
	"context"
	"strings"
)

// planner is the interface for decomposing objectives into plans.
type planner interface {
	Plan(ctx context.Context, objective string, projectKey string) (AutonomousGoalArtifact, error)
}

// Planner decomposes objectives into executable child slices.
type Planner struct{}

func (p *Planner) Plan(ctx context.Context, objective string, projectKey string) (AutonomousGoalArtifact, error) {
	lower := strings.ToLower(objective)
	var slices []string
	var verification []string

	slices = append(slices, objective)
	verification = append(verification, "echo verify")

	if strings.Contains(lower, "build") || strings.Contains(lower, "implement") || strings.Contains(lower, "create") {
		slices = append(slices, "verify "+objective)
	}
	if strings.Contains(lower, "test") || strings.Contains(lower, "verify") {
		verification = append(verification, "go test ./...")
	}
	if strings.Contains(lower, "refactor") || strings.Contains(lower, "clean") {
		slices = append(slices, "lint "+objective)
	}

	return AutonomousGoalArtifact{
		Type:       "autonomous_goal",
		Version:    1,
		Objective:  objective,
		ProjectKey: projectKey,
		Plan: GoalPlan{
			Strategy:             "direct_work",
			Slices:               slices,
			VerificationCommands: verification,
		},
		MaxReplan: 3,
	}, nil
}
