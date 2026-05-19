package factoryengine

import (
	"context"
	"fmt"
	"time"

	"odin-os/internal/store/sqlite"
)

type reconcilerStore interface {
	ListFactoryRunsByStatus(ctx context.Context, status string) ([]sqlite.FactoryRun, error)
	UpdateFactoryRunStatus(ctx context.Context, params sqlite.UpdateFactoryRunStatusParams) (sqlite.FactoryRun, error)
	GetTask(ctx context.Context, id int64) (sqlite.Task, error)
	CreateFactoryEvent(ctx context.Context, params sqlite.CreateFactoryEventParams) (sqlite.FactoryEvent, error)
}

type Reconciler struct {
	Store          reconcilerStore
	StaleThreshold time.Duration
}

func (r *Reconciler) Sweep(ctx context.Context) error {
	active, err := r.Store.ListFactoryRunsByStatus(ctx, "active")
	if err != nil {
		return fmt.Errorf("list active runs: %w", err)
	}

	cutoff := time.Now().Add(-r.StaleThreshold)
	for _, run := range active {
		if run.UpdatedAt.After(cutoff) {
			continue
		}
		task, err := r.Store.GetTask(ctx, run.WorkItemID)
		if err != nil {
			continue
		}

		if isTerminalTaskStatus(task.Status) {
			now := time.Now()
			_, _ = r.Store.UpdateFactoryRunStatus(ctx, sqlite.UpdateFactoryRunStatusParams{
				ID: run.ID, CurrentStage: run.CurrentStage, Status: "closed",
				CompletedAt: &now,
				RetryCount:  run.RetryCount,
			})
			_, _ = r.Store.CreateFactoryEvent(ctx, sqlite.CreateFactoryEventParams{
				FactoryRunID: run.ID, EventType: "reconciler_heal",
				Payload:    fmt.Sprintf(`{"reason":"task_terminal","task_status":"%s"}`, task.Status),
				OccurredAt: time.Now(),
			})
		}
	}
	return nil
}

func isTerminalTaskStatus(status string) bool {
	return status == "completed" || status == "failed" || status == "canceled"
}
