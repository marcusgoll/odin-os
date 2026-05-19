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
	Store            store
	JobService       jobs.Service
	Supervision      supervision.Service
	Planner          planner
	SecurityReviewer *SecurityReviewer
	Dispatcher       *Dispatcher
	Monitor          *Monitor
	RePlanner        *RePlanner
	Paused           atomic.Bool
}

// NewService creates an Autopilot Service with all components.
func NewService(store *sqlite.Store, jobService jobs.Service, sup supervision.Service) *Service {
	planner := &Planner{}
	return &Service{
		Store:            store,
		JobService:       jobService,
		Supervision:      sup,
		Planner:          planner,
		SecurityReviewer: &SecurityReviewer{},
		Dispatcher:       &Dispatcher{Store: store},
		Monitor:          &Monitor{Store: store},
		RePlanner:        &RePlanner{Planner: planner},
	}
}

// Tick processes one state transition per goal. It is safe to call repeatedly.
// Each goal is tracked in a per-tick processed set so that a goal transitioned
// by one handler is skipped by all subsequent handlers in the same tick.
func (s *Service) Tick(ctx context.Context) error {
	if s.Paused.Load() {
		return nil
	}
	processed := make(map[int64]bool)
	if err := s.tickQueued(ctx, processed); err != nil {
		return err
	}
	if err := s.tickPlanning(ctx, processed); err != nil {
		return err
	}
	if err := s.tickPlanReview(ctx, processed); err != nil {
		return err
	}
	if err := s.tickRunning(ctx, processed); err != nil {
		return err
	}
	if err := s.tickMonitoring(ctx, processed); err != nil {
		return err
	}
	if err := s.tickReplanning(ctx, processed); err != nil {
		return err
	}
	return nil
}

func (s *Service) tickQueued(ctx context.Context, processed map[int64]bool) error {
	goals, err := s.Store.ListTasksByWorkKindAndStatus(ctx, "autonomous_goal", string(GoalQueued))
	if err != nil {
		return fmt.Errorf("list queued goals: %w", err)
	}
	for _, task := range goals {
		if processed[task.ID] {
			continue
		}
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
		processed[task.ID] = true
	}
	return nil
}

func (s *Service) tickPlanning(ctx context.Context, processed map[int64]bool) error {
	goals, err := s.Store.ListTasksByWorkKindAndStatus(ctx, "autonomous_goal", string(GoalPlanning))
	if err != nil {
		return fmt.Errorf("list planning goals: %w", err)
	}
	for _, task := range goals {
		if processed[task.ID] {
			continue
		}
		var artifact AutonomousGoalArtifact
		if err := json.Unmarshal([]byte(task.ArtifactsJSON), &artifact); err != nil {
			return fmt.Errorf("unmarshal artifact for goal %d: %w", task.ID, err)
		}
		status, risks, err := s.SecurityReviewer.Review(ctx, artifact)
		if err != nil {
			return fmt.Errorf("security review goal %d: %w", task.ID, err)
		}
		artifact.SecurityReview = SecurityReviewResult{
			Status:               status,
			Risks:                risks,
			ReviewerDelegationID: 0,
		}
		artifactJSON, err := json.Marshal(artifact)
		if err != nil {
			return fmt.Errorf("marshal artifact for goal %d: %w", task.ID, err)
		}
		nextStatus := string(GoalPlanReview)
		summary := "autopilot tick: planning → plan_review"
		if status == "rejected" {
			nextStatus = string(GoalReplanning)
			summary = "autopilot tick: planning → replanning (rejected)"
		}
		if _, err := s.Store.UpdateTaskStatus(ctx, sqlite.UpdateTaskStatusParams{
			TaskID:        task.ID,
			Status:        nextStatus,
			Summary:       summary,
			ArtifactsJSON: string(artifactJSON),
		}); err != nil {
			return fmt.Errorf("update goal %d to %s: %w", task.ID, nextStatus, err)
		}
		processed[task.ID] = true
	}
	return nil
}

func (s *Service) tickPlanReview(ctx context.Context, processed map[int64]bool) error {
	goals, err := s.Store.ListTasksByWorkKindAndStatus(ctx, "autonomous_goal", string(GoalPlanReview))
	if err != nil {
		return fmt.Errorf("list plan_review goals: %w", err)
	}
	for _, task := range goals {
		if processed[task.ID] {
			continue
		}
		var artifact AutonomousGoalArtifact
		if err := json.Unmarshal([]byte(task.ArtifactsJSON), &artifact); err != nil {
			return fmt.Errorf("unmarshal artifact for goal %d: %w", task.ID, err)
		}
		if artifact.SecurityReview.Status != "approved" && artifact.SecurityReview.Status != "risk_accepted" {
			continue
		}
		children, err := s.Dispatcher.Dispatch(ctx, task, artifact)
		if err != nil {
			return fmt.Errorf("dispatch goal %d: %w", task.ID, err)
		}
		artifact.ChildWorkItems = children
		artifactJSON, err := json.Marshal(artifact)
		if err != nil {
			return fmt.Errorf("marshal artifact for goal %d: %w", task.ID, err)
		}
		if _, err := s.Store.UpdateTaskStatus(ctx, sqlite.UpdateTaskStatusParams{
			TaskID:        task.ID,
			Status:        string(GoalRunning),
			Summary:       "autopilot tick: plan_review → running",
			ArtifactsJSON: string(artifactJSON),
		}); err != nil {
			return fmt.Errorf("update goal %d to running: %w", task.ID, err)
		}
		processed[task.ID] = true
	}
	return nil
}

func (s *Service) tickRunning(ctx context.Context, processed map[int64]bool) error {
	goals, err := s.Store.ListTasksByWorkKindAndStatus(ctx, "autonomous_goal", string(GoalRunning))
	if err != nil {
		return fmt.Errorf("list running goals: %w", err)
	}
	for _, task := range goals {
		if processed[task.ID] {
			continue
		}
		var artifact AutonomousGoalArtifact
		if err := json.Unmarshal([]byte(task.ArtifactsJSON), &artifact); err != nil {
			return fmt.Errorf("unmarshal artifact for goal %d: %w", task.ID, err)
		}
		if len(artifact.ChildWorkItems) == 0 {
			continue
		}
		if _, err := s.Store.UpdateTaskStatus(ctx, sqlite.UpdateTaskStatusParams{
			TaskID:        task.ID,
			Status:        string(GoalMonitoring),
			Summary:       "autopilot tick: running → monitoring",
			ArtifactsJSON: task.ArtifactsJSON,
		}); err != nil {
			return fmt.Errorf("update goal %d to monitoring: %w", task.ID, err)
		}
		processed[task.ID] = true
	}
	return nil
}

func (s *Service) tickMonitoring(ctx context.Context, processed map[int64]bool) error {
	goals, err := s.Store.ListTasksByWorkKindAndStatus(ctx, "autonomous_goal", string(GoalMonitoring))
	if err != nil {
		return fmt.Errorf("list monitoring goals: %w", err)
	}
	for _, task := range goals {
		if processed[task.ID] {
			continue
		}
		var artifact AutonomousGoalArtifact
		if err := json.Unmarshal([]byte(task.ArtifactsJSON), &artifact); err != nil {
			return fmt.Errorf("unmarshal artifact for goal %d: %w", task.ID, err)
		}
		if len(artifact.ChildWorkItems) == 0 {
			continue
		}
		status, reason, err := s.Monitor.Poll(ctx, task, artifact.ChildWorkItems)
		if err != nil {
			return fmt.Errorf("monitor goal %d: %w", task.ID, err)
		}
		nextStatus := string(GoalMonitoring)
		summary := "autopilot tick: still monitoring"
		switch status {
		case "completed":
			nextStatus = string(GoalCompleted)
			summary = "autopilot tick: monitoring → completed"
		case "failed":
			nextStatus = string(GoalReplanning)
			summary = "autopilot tick: monitoring → replanning: " + reason
		}
		if nextStatus != string(GoalMonitoring) {
			if _, err := s.Store.UpdateTaskStatus(ctx, sqlite.UpdateTaskStatusParams{
				TaskID:        task.ID,
				Status:        nextStatus,
				Summary:       summary,
				ArtifactsJSON: task.ArtifactsJSON,
			}); err != nil {
				return fmt.Errorf("update goal %d to %s: %w", task.ID, nextStatus, err)
			}
			processed[task.ID] = true
		}
	}
	return nil
}

func (s *Service) tickReplanning(ctx context.Context, processed map[int64]bool) error {
	goals, err := s.Store.ListTasksByWorkKindAndStatus(ctx, "autonomous_goal", string(GoalReplanning))
	if err != nil {
		return fmt.Errorf("list replanning goals: %w", err)
	}
	for _, task := range goals {
		if processed[task.ID] {
			continue
		}
		var artifact AutonomousGoalArtifact
		if err := json.Unmarshal([]byte(task.ArtifactsJSON), &artifact); err != nil {
			return fmt.Errorf("unmarshal artifact for goal %d: %w", task.ID, err)
		}
		if artifact.ReplanCount >= artifact.MaxReplan {
			if _, err := s.Store.UpdateTaskStatus(ctx, sqlite.UpdateTaskStatusParams{
				TaskID:        task.ID,
				Status:        string(GoalFailed),
				Summary:       "autopilot tick: replanning → failed (max replans)",
				ArtifactsJSON: task.ArtifactsJSON,
			}); err != nil {
				return fmt.Errorf("update goal %d to failed: %w", task.ID, err)
			}
			processed[task.ID] = true
			continue
		}
		newArtifact, err := s.RePlanner.Replan(ctx, artifact, "")
		if err != nil {
			if newArtifact.TerminalReason == "infinite_loop" {
				newArtifactJSON, _ := json.Marshal(newArtifact)
				if _, err := s.Store.UpdateTaskStatus(ctx, sqlite.UpdateTaskStatusParams{
					TaskID:        task.ID,
					Status:        string(GoalAborted),
					Summary:       "autopilot tick: replanning → aborted (infinite loop)",
					ArtifactsJSON: string(newArtifactJSON),
				}); err != nil {
					return fmt.Errorf("update goal %d to aborted: %w", task.ID, err)
				}
				processed[task.ID] = true
				continue
			}
			return fmt.Errorf("replan goal %d: %w", task.ID, err)
		}
		newArtifactJSON, err := json.Marshal(newArtifact)
		if err != nil {
			return fmt.Errorf("marshal artifact for goal %d: %w", task.ID, err)
		}
		if _, err := s.Store.UpdateTaskStatus(ctx, sqlite.UpdateTaskStatusParams{
			TaskID:        task.ID,
			Status:        string(GoalPlanReview),
			Summary:       "autopilot tick: replanning → plan_review",
			ArtifactsJSON: string(newArtifactJSON),
		}); err != nil {
			return fmt.Errorf("update goal %d to plan_review: %w", task.ID, err)
		}
		processed[task.ID] = true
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
