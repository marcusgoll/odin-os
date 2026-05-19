// Package autopilot provides autonomous execution for odin-os goals.
package autopilot

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"

	"odin-os/internal/runtime/jobs"
	"odin-os/internal/runtime/supervision"
	"odin-os/internal/store/sqlite"
)

// store is the narrow interface the autopilot service requires from the store.
type store interface {
	CreateTask(ctx context.Context, params sqlite.CreateTaskParams) (sqlite.Task, error)
	GetTask(ctx context.Context, id int64) (sqlite.Task, error)
	GetTaskByProjectAndKey(ctx context.Context, projectID int64, key string) (sqlite.Task, error)
	UpdateTaskStatus(ctx context.Context, params sqlite.UpdateTaskStatusParams) (sqlite.Task, error)
	ListTasksByWorkKindAndStatus(ctx context.Context, workKind, status string) ([]sqlite.Task, error)
	BlockTask(ctx context.Context, params sqlite.BlockTaskParams) (sqlite.Task, error)
	RequeueTaskAt(ctx context.Context, params sqlite.RequeueTaskAtParams) (sqlite.Task, error)
}

// Service drives autonomous goals through their lifecycle.
type Service struct {
	Store       store
	JobService  jobs.Service
	Supervision supervision.Service
	Planner     planner
	Paused      atomic.Bool
}

// NewService creates an Autopilot Service with the default planner.
func NewService(store *sqlite.Store, jobService jobs.Service, sup supervision.Service) *Service {
	return &Service{
		Store:       store,
		JobService:  jobService,
		Supervision: sup,
		Planner:     &Planner{},
	}
}

// Tick processes one state transition per goal. It is safe to call repeatedly.
func (s *Service) Tick(ctx context.Context) error {
	if s.Paused.Load() {
		return nil
	}
	goals, err := s.Store.ListTasksByWorkKindAndStatus(ctx, "autonomous_goal", string(GoalQueued))
	if err != nil {
		return fmt.Errorf("list queued goals: %w", err)
	}
	for _, task := range goals {
		// Extract current objective/projectKey from artifact JSON if present.
		// Malformed ArtifactsJSON intentionally falls back to empty strings.
		var current AutonomousGoalArtifact
		if err := json.Unmarshal([]byte(task.ArtifactsJSON), &current); err == nil {
			// use decoded values; on error fall through to empty strings
		}
		artifact, err := s.Planner.Plan(ctx, current.Objective, current.ProjectKey)
		if err != nil {
			return fmt.Errorf("plan goal %d: %w", task.ID, err)
		}
		artifactJSON, err := json.Marshal(artifact)
		if err != nil {
			return fmt.Errorf("marshal artifact for goal %d: %w", task.ID, err)
		}
		if _, err := s.Store.UpdateTaskStatus(ctx, sqlite.UpdateTaskStatusParams{
			TaskID:        task.ID,
			Status:        string(GoalPlanning),
			Summary:       "autopilot tick: queued → planning",
			ArtifactsJSON: string(artifactJSON),
		}); err != nil {
			return fmt.Errorf("update goal %d to planning: %w", task.ID, err)
		}
	}
	return nil
}

// Pause stops the service from advancing goals.
func (s *Service) Pause() {
	s.Paused.Store(true)
}

// Resume allows the service to advance goals again.
func (s *Service) Resume() {
	s.Paused.Store(false)
}
