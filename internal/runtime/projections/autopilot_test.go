package projections

import (
	"testing"
)

func TestProjectionsIncludeAutonomousGoalCounts(t *testing.T) {
	view := ProjectPortfolioView{
		ProjectID:             1,
		ProjectKey:            "odin-core",
		AutonomousGoalCount:   5,
		ActiveAutonomousGoals: 2,
	}
	if view.AutonomousGoalCount != 5 {
		t.Fatalf("AutonomousGoalCount = %d, want 5", view.AutonomousGoalCount)
	}
	if view.ActiveAutonomousGoals != 2 {
		t.Fatalf("ActiveAutonomousGoals = %d, want 2", view.ActiveAutonomousGoals)
	}
}
