package autopilot

import (
	"context"
	"fmt"

	"odin-os/internal/store/sqlite"
)

// Dispatcher creates child work items for an approved plan.
type Dispatcher struct {
	Store store
}

// Dispatch creates child tasks for each slice in the plan.
func (d *Dispatcher) Dispatch(ctx context.Context, parentTask sqlite.Task, artifact AutonomousGoalArtifact) ([]string, error) {
	var children []string
	for i, slice := range artifact.Plan.Slices {
		key := fmt.Sprintf("%s-child-%d", parentTask.Key, i)
		if artifact.ReplanCount > 0 {
			key = fmt.Sprintf("%s-replan-%d", key, artifact.ReplanCount)
		}
		task, err := d.Store.CreateTask(ctx, sqlite.CreateTaskParams{
			ProjectID: parentTask.ProjectID,
			Title:     slice,
			Key:       key,
			WorkKind:  "task",
		})
		if err != nil {
			return children, fmt.Errorf("create child task: %w", err)
		}
		children = append(children, task.Key)
	}
	return children, nil
}
