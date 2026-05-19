package factoryengine

import (
	"context"
	"fmt"

	factorysvc "odin-os/internal/runtime/factory"
	"odin-os/internal/store/sqlite"
)

type intakeStore interface {
	ListApprovedIntakeItemsWithoutFactoryRun(ctx context.Context) ([]sqlite.IntakeItem, error)
	CountFactoryRunsByStatus(ctx context.Context, status string) (int, error)
	CreateFactoryRun(ctx context.Context, params sqlite.CreateFactoryRunParams) (sqlite.FactoryRun, error)
	BlockTask(ctx context.Context, params sqlite.BlockTaskParams) (sqlite.Task, error)
}

type IntakeConnector struct {
	Store          intakeStore
	FactoryService factorysvc.Service
	MaxQueueDepth  int
}

func (c *IntakeConnector) Pull(ctx context.Context) (int, error) {
	if c.MaxQueueDepth > 0 {
		queued, err := c.Store.CountFactoryRunsByStatus(ctx, "queued")
		if err != nil {
			return 0, fmt.Errorf("count queued runs: %w", err)
		}
		waiting, err := c.Store.CountFactoryRunsByStatus(ctx, "waiting")
		if err != nil {
			return 0, fmt.Errorf("count waiting runs: %w", err)
		}
		if queued+waiting >= c.MaxQueueDepth {
			return 0, nil
		}
	}

	items, err := c.Store.ListApprovedIntakeItemsWithoutFactoryRun(ctx)
	if err != nil {
		return 0, fmt.Errorf("list intake items: %w", err)
	}

	created := 0
	for _, item := range items {
		admission, err := c.FactoryService.PromoteAcceptedIntake(ctx, item, "", nil)
		if err != nil {
			return created, fmt.Errorf("promote intake-%d: %w", item.ID, err)
		}

		if _, err := c.Store.BlockTask(ctx, sqlite.BlockTaskParams{
			TaskID: admission.Task.ID,
			Reason: "factory_queued",
		}); err != nil {
			return created, fmt.Errorf("block task-%d: %w", admission.Task.ID, err)
		}

		_, err = c.Store.CreateFactoryRun(ctx, sqlite.CreateFactoryRunParams{
			WorkItemID:   admission.Task.ID,
			LaneType:     "generic",
			CurrentStage: "queued",
			Status:       "queued",
		})
		if err != nil {
			return created, fmt.Errorf("create factory run for task-%d: %w", admission.Task.ID, err)
		}
		created++
	}
	return created, nil
}
