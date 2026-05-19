package factoryengine

import (
	"context"
	"fmt"
	"time"

	factorysvc "odin-os/internal/runtime/factory"
	"odin-os/internal/store/sqlite"
)

type Service struct {
	Store          *sqlite.Store
	FactoryService factorysvc.Service
	Scheduler      *Scheduler
	Connector      *IntakeConnector
	Tracker        *PhaseTracker
	Reconciler     *Reconciler
	Governor       *CapacityGovernor
	Paused         bool
}

func NewService(store *sqlite.Store, factoryService factorysvc.Service) *Service {
	gov := &CapacityGovernor{Store: store, DefaultLimit: 5}
	sched := &Scheduler{Store: store, Governor: gov}
	conn := &IntakeConnector{
		Store:          store,
		FactoryService: factoryService,
		MaxQueueDepth:  100,
	}
	track := &PhaseTracker{Store: store}
	rec := &Reconciler{Store: store, StaleThreshold: 10 * time.Minute}
	return &Service{
		Store: store, FactoryService: factoryService,
		Governor: gov, Scheduler: sched, Connector: conn,
		Tracker: track, Reconciler: rec,
	}
}

func (s *Service) Tick(ctx context.Context) error {
	if s.Paused {
		return nil
	}
	if _, err := s.Connector.Pull(ctx); err != nil {
		return fmt.Errorf("intake pull: %w", err)
	}
	if err := s.Scheduler.Tick(ctx); err != nil {
		return fmt.Errorf("scheduler tick: %w", err)
	}
	if err := s.Tracker.Tick(ctx); err != nil {
		return fmt.Errorf("tracker tick: %w", err)
	}
	if err := s.Reconciler.Sweep(ctx); err != nil {
		return fmt.Errorf("reconciler sweep: %w", err)
	}
	return nil
}

func (s *Service) Pause(ctx context.Context) error {
	s.Paused = true
	runs, _ := s.Store.ListFactoryRunsByStatus(ctx, "queued")
	waiting, _ := s.Store.ListFactoryRunsByStatus(ctx, "waiting")
	runs = append(runs, waiting...)
	for _, run := range runs {
		_ = s.Scheduler.BlockRun(ctx, run.ID)
	}
	return nil
}

func (s *Service) Resume(ctx context.Context) error {
	s.Paused = false
	return nil
}

func (s *Service) RetryRun(ctx context.Context, runID int64) error {
	run, err := s.Store.GetFactoryRun(ctx, runID)
	if err != nil {
		return err
	}
	if run.Status != "failed" {
		return fmt.Errorf("run %d is not failed", runID)
	}
	_, err = s.Store.UpdateFactoryRunStatus(ctx, sqlite.UpdateFactoryRunStatusParams{
		ID: run.ID, CurrentStage: run.CurrentStage, Status: "queued",
		RetryCount: run.RetryCount + 1,
	})
	return err
}

func (s *Service) AbortRun(ctx context.Context, runID int64) error {
	run, err := s.Store.GetFactoryRun(ctx, runID)
	if err != nil {
		return err
	}
	task, err := s.Store.GetTask(ctx, run.WorkItemID)
	if err != nil {
		return err
	}
	if task.Status == "blocked" {
		_, _ = s.Store.RequeueTaskAt(ctx, sqlite.RequeueTaskAtParams{
			TaskID: task.ID, NextEligibleAt: time.Now().Add(24 * time.Hour),
		})
	}
	now := time.Now()
	_, err = s.Store.UpdateFactoryRunStatus(ctx, sqlite.UpdateFactoryRunStatusParams{
		ID: run.ID, CurrentStage: run.CurrentStage, Status: "closed",
		CompletedAt: &now,
		RetryCount:  run.RetryCount,
	})
	return err
}

type FloorStatus struct {
	ActiveCount    int            `json:"active_count"`
	QueuedCount    int            `json:"queued_count"`
	WaitingCount   int            `json:"waiting_count"`
	FailedCount    int            `json:"failed_count"`
	ClosedCount    int            `json:"closed_count"`
	StageBreakdown map[string]int `json:"stage_breakdown"`
}

func (s *Service) FloorStatus(ctx context.Context) (FloorStatus, error) {
	statuses := []string{"active", "queued", "waiting", "failed", "closed"}
	result := FloorStatus{StageBreakdown: make(map[string]int)}
	for _, st := range statuses {
		count, err := s.Store.CountFactoryRunsByStatus(ctx, st)
		if err != nil {
			return result, err
		}
		switch st {
		case "active":
			result.ActiveCount = count
		case "queued":
			result.QueuedCount = count
		case "waiting":
			result.WaitingCount = count
		case "failed":
			result.FailedCount = count
		case "closed":
			result.ClosedCount = count
		}
	}

	active, err := s.Store.ListFactoryRunsByStatus(ctx, "active")
	if err != nil {
		return result, err
	}
	for _, run := range active {
		result.StageBreakdown[run.CurrentStage]++
	}
	return result, nil
}
