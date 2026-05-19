package autopilot

import (
	"context"
	"fmt"

	"odin-os/internal/store/sqlite"
)

// Monitor polls child work item statuses.
type Monitor struct {
	Store store
}

// Poll returns "completed" if all children are completed, "failed" if any child
// failed or was canceled, and "monitoring" if children are still in progress.
func (m *Monitor) Poll(ctx context.Context, parentTask sqlite.Task, childKeys []string) (status string, reason string, err error) {
	for _, key := range childKeys {
		task, err := m.Store.GetTaskByProjectAndKey(ctx, parentTask.ProjectID, key)
		if err != nil {
			return "", "", fmt.Errorf("get child task %q: %w", key, err)
		}
		if task.Status == "failed" || task.Status == "canceled" {
			return "failed", fmt.Sprintf("child %s %s", key, task.Status), nil
		}
		if task.Status != "completed" {
			return "monitoring", "", nil
		}
	}
	return "completed", "", nil
}
