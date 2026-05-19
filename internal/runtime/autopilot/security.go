package autopilot

import "context"

// SecurityReviewer evaluates plans for risks.
// v1 stub: always approves. Real delegation integration in v2.
type SecurityReviewer struct{}

// Review returns the security decision for a plan artifact.
func (s *SecurityReviewer) Review(ctx context.Context, artifact AutonomousGoalArtifact) (string, []string, error) {
	return "approved", nil, nil
}
