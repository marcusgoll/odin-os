package factoryengine

import (
	"context"
	"encoding/json"
	"fmt"

	factorysvc "odin-os/internal/runtime/factory"
	"odin-os/internal/store/sqlite"
)

type trackerStore interface {
	ListFactoryRunsByStatus(ctx context.Context, status string) ([]sqlite.FactoryRun, error)
	UpdateFactoryRunStatus(ctx context.Context, params sqlite.UpdateFactoryRunStatusParams) (sqlite.FactoryRun, error)
	GetTask(ctx context.Context, id int64) (sqlite.Task, error)
}

type PhaseTracker struct {
	Store trackerStore
}

func (t *PhaseTracker) Tick(ctx context.Context) error {
	active, err := t.Store.ListFactoryRunsByStatus(ctx, "active")
	if err != nil {
		return fmt.Errorf("list active runs: %w", err)
	}

	for _, run := range active {
		task, err := t.Store.GetTask(ctx, run.WorkItemID)
		if err != nil {
			continue
		}
		phase := extractLatestPhase(task)
		if phase != "" && phase != run.CurrentStage {
			_, _ = t.Store.UpdateFactoryRunStatus(ctx, sqlite.UpdateFactoryRunStatusParams{
				ID: run.ID, CurrentStage: phase, Status: run.Status,
				RetryCount: run.RetryCount,
			})
		}
	}
	return nil
}

func extractLatestPhase(task sqlite.Task) string {
	var artifacts []factorysvc.PhaseEvidenceInput
	if err := json.Unmarshal([]byte(task.ArtifactsJSON), &artifacts); err != nil {
		return ""
	}
	if len(artifacts) == 0 {
		return ""
	}
	return string(artifacts[len(artifacts)-1].Phase)
}
