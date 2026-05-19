package factoryengine

import (
	"context"
	"fmt"
	"time"

	"odin-os/internal/store/sqlite"
)

type schedulerStore interface {
	ListFactoryRunsReadyForAdvancement(ctx context.Context) ([]sqlite.FactoryRun, error)
	GetFactoryRun(ctx context.Context, id int64) (sqlite.FactoryRun, error)
	UpdateFactoryRunStatus(ctx context.Context, params sqlite.UpdateFactoryRunStatusParams) (sqlite.FactoryRun, error)
	GetTask(ctx context.Context, id int64) (sqlite.Task, error)
	BlockTask(ctx context.Context, params sqlite.BlockTaskParams) (sqlite.Task, error)
	RequeueTaskAt(ctx context.Context, params sqlite.RequeueTaskAtParams) (sqlite.Task, error)
	CreateFactoryEvent(ctx context.Context, params sqlite.CreateFactoryEventParams) (sqlite.FactoryEvent, error)
}

type Scheduler struct {
	Store    schedulerStore
	Governor *CapacityGovernor
}

func (s *Scheduler) Tick(ctx context.Context) error {
	ready, err := s.Store.ListFactoryRunsReadyForAdvancement(ctx)
	if err != nil {
		return fmt.Errorf("list ready runs: %w", err)
	}

	for _, run := range ready {
		decision, err := s.Governor.Evaluate(ctx, run.LaneType, run.CurrentStage)
		if err != nil {
			return fmt.Errorf("evaluate run %d: %w", run.ID, err)
		}

		if decision == Admit {
			if err := s.admitRun(ctx, run); err != nil {
				return fmt.Errorf("admit run %d: %w", run.ID, err)
			}
		} else {
			if run.Status != "waiting" {
				if _, err := s.Store.UpdateFactoryRunStatus(ctx, sqlite.UpdateFactoryRunStatusParams{
					ID: run.ID, CurrentStage: run.CurrentStage, Status: "waiting",
					RetryCount: run.RetryCount,
				}); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (s *Scheduler) admitRun(ctx context.Context, run sqlite.FactoryRun) error {
	task, err := s.Store.GetTask(ctx, run.WorkItemID)
	if err != nil {
		return fmt.Errorf("get task: %w", err)
	}

	if task.Status == "blocked" {
		if _, err := s.Store.RequeueTaskAt(ctx, sqlite.RequeueTaskAtParams{
			TaskID:         task.ID,
			NextEligibleAt: time.Now(),
		}); err != nil {
			return fmt.Errorf("requeue task: %w", err)
		}
	}

	_, err = s.Store.UpdateFactoryRunStatus(ctx, sqlite.UpdateFactoryRunStatusParams{
		ID: run.ID, CurrentStage: run.CurrentStage, Status: "active",
		RetryCount: run.RetryCount,
	})
	if err != nil {
		return fmt.Errorf("update run: %w", err)
	}

	_, err = s.Store.CreateFactoryEvent(ctx, sqlite.CreateFactoryEventParams{
		FactoryRunID: run.ID, EventType: "stage_admitted",
		Payload:    fmt.Sprintf(`{"stage":"%s"}`, run.CurrentStage),
		OccurredAt: time.Now(),
	})
	return err
}

func (s *Scheduler) BlockRun(ctx context.Context, runID int64) error {
	run, err := s.Store.GetFactoryRun(ctx, runID)
	if err != nil {
		return err
	}
	task, err := s.Store.GetTask(ctx, run.WorkItemID)
	if err != nil {
		return err
	}
	if task.Status == "queued" {
		if _, err := s.Store.BlockTask(ctx, sqlite.BlockTaskParams{TaskID: task.ID, Reason: "factory_queued"}); err != nil {
			return err
		}
	}
	_, err = s.Store.UpdateFactoryRunStatus(ctx, sqlite.UpdateFactoryRunStatusParams{
		ID: run.ID, CurrentStage: run.CurrentStage, Status: "queued",
		RetryCount: run.RetryCount,
	})
	return err
}
