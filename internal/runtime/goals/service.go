package goals

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	cliscope "odin-os/internal/cli/scope"
	"odin-os/internal/runtime/delegations"
	"odin-os/internal/store/sqlite"
)

type Service struct {
	Store       *sqlite.Store
	Delegations RunAgent
}

type RunAgent interface {
	RunAgent(context.Context, delegations.RunInput) (sqlite.Task, *sqlite.Run, delegations.RunResult, error)
}

type GoalRunState struct {
	Goal      sqlite.Goal
	ActiveRun *sqlite.GoalRun
	Runs      []sqlite.GoalRun
}

type StartDecision struct {
	Allowed     bool
	Reason      string
	ActiveRunID *int64
}

const (
	TickActionObserved = "observed"
	TickActionSkipped  = "skipped"
	TickActionStarted  = "started"
	TickActionBlocked  = "blocked"

	TickReasonCreatedNeedsPlanning = "created_goal_requires_planning"
	TickReasonApprovalRequired     = "approval_required"
	TickReasonApprovedStarted      = "approved_for_execution_started"
	TickReasonActiveRunExists      = "active_goal_run_exists"
	TickReasonNextWakePending      = "next_wake_pending"
	TickReasonNoExecutor           = "no_executor"
	TickReasonDelegationRequested  = "delegation_requested"
	TickReasonDelegationFailed     = "delegation_failed"
	TickReasonStatusSkipped        = "status_skipped"
)

type TickResult struct {
	Observed int              `json:"observed"`
	Started  int              `json:"started"`
	Blocked  int              `json:"blocked"`
	Skipped  int              `json:"skipped"`
	Results  []TickGoalResult `json:"results"`
}

type TickGoalResult struct {
	GoalID         int64             `json:"goal_id"`
	PreviousStatus sqlite.GoalStatus `json:"previous_status"`
	Status         sqlite.GoalStatus `json:"status"`
	Action         string            `json:"action"`
	Reason         string            `json:"reason,omitempty"`
	GoalRunID      *int64            `json:"goal_run_id,omitempty"`
}

func NewService(store *sqlite.Store) Service {
	return Service{Store: store}
}

func (service Service) GetGoalRunState(ctx context.Context, goalID int64) (GoalRunState, error) {
	if service.Store == nil {
		return GoalRunState{}, fmt.Errorf("goal service requires store")
	}
	goal, err := service.Store.GetGoal(ctx, goalID)
	if err != nil {
		return GoalRunState{}, err
	}
	runs, err := service.Store.ListGoalRunsByGoalID(ctx, goalID)
	if err != nil {
		return GoalRunState{}, err
	}
	activeRun, err := service.Store.GetActiveGoalRunByGoalID(ctx, goalID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return GoalRunState{}, err
	}
	state := GoalRunState{
		Goal: goal,
		Runs: runs,
	}
	if err == nil {
		state.ActiveRun = &activeRun
	}
	return state, nil
}

func (service Service) CanStartRun(ctx context.Context, goalID int64) (StartDecision, error) {
	state, err := service.GetGoalRunState(ctx, goalID)
	if err != nil {
		return StartDecision{}, err
	}
	if state.ActiveRun != nil {
		return StartDecision{
			Allowed:     false,
			Reason:      "active_goal_run_exists",
			ActiveRunID: &state.ActiveRun.ID,
		}, nil
	}
	return StartDecision{
		Allowed: true,
		Reason:  "no_active_goal_run",
	}, nil
}

func (service Service) Tick(ctx context.Context) (TickResult, error) {
	if service.Store == nil {
		return TickResult{}, fmt.Errorf("goal service requires store")
	}
	goals, err := service.Store.ListGoals(ctx, sqlite.ListGoalsParams{})
	if err != nil {
		return TickResult{}, err
	}
	result := TickResult{
		Results: make([]TickGoalResult, 0, len(goals)),
	}
	for _, goal := range goals {
		goalResult, err := service.tickGoal(ctx, goal)
		if err != nil {
			return TickResult{}, err
		}
		result.Observed++
		switch goalResult.Action {
		case TickActionStarted:
			result.Started++
		case TickActionBlocked:
			result.Blocked++
		case TickActionSkipped:
			result.Skipped++
		}
		result.Results = append(result.Results, goalResult)
	}
	return result, nil
}

func (service Service) tickGoal(ctx context.Context, goal sqlite.Goal) (TickGoalResult, error) {
	switch goal.Status {
	case sqlite.GoalStatusCreated:
		return service.observe(ctx, goal, TickActionObserved, TickReasonCreatedNeedsPlanning, goal.Status, nil)
	case sqlite.GoalStatusPlanned:
		return service.observe(ctx, goal, TickActionSkipped, TickReasonApprovalRequired, goal.Status, nil)
	case sqlite.GoalStatusApprovedForExecution:
		return service.startApprovedGoal(ctx, goal)
	case sqlite.GoalStatusRunning:
		return service.blockRunningGoalWithoutExecutor(ctx, goal)
	case sqlite.GoalStatusBlocked, sqlite.GoalStatusCompleted, sqlite.GoalStatusWaitingForHuman, sqlite.GoalStatusWaitingForExternal, sqlite.GoalStatusVerifying:
		return service.observe(ctx, goal, TickActionSkipped, TickReasonStatusSkipped, goal.Status, nil)
	default:
		return service.observe(ctx, goal, TickActionSkipped, TickReasonStatusSkipped, goal.Status, nil)
	}
}

func (service Service) startApprovedGoal(ctx context.Context, goal sqlite.Goal) (TickGoalResult, error) {
	decision, err := service.CanStartRun(ctx, goal.ID)
	if err != nil {
		return TickGoalResult{}, err
	}
	if !decision.Allowed {
		return service.observe(ctx, goal, TickActionSkipped, TickReasonActiveRunExists, goal.Status, decision.ActiveRunID)
	}
	run, err := service.Store.CreateGoalRun(ctx, sqlite.CreateGoalRunParams{
		GoalID:      goal.ID,
		Status:      sqlite.GoalRunStatusRunning,
		Attempts:    1,
		MaxAttempts: 1,
		LeaseOwner:  "goal_tick",
	})
	if err != nil {
		return TickGoalResult{}, err
	}
	updated, err := service.Store.TransitionGoal(ctx, sqlite.TransitionGoalParams{
		GoalID: goal.ID,
		Status: sqlite.GoalStatusRunning,
		Actor:  "goal_runner",
		Reason: TickReasonApprovedStarted,
	})
	if err != nil {
		return TickGoalResult{}, err
	}
	runID := run.ID
	if service.Delegations == nil {
		return service.observe(ctx, goal, TickActionStarted, TickReasonApprovedStarted, updated.Status, &runID)
	}

	if err := service.startDelegatedExecution(ctx, goal); err != nil {
		return service.blockGoalRunForDelegationFailure(ctx, goal, &runID, err)
	}
	return service.recordDelegationEvidence(ctx, goal, runID)
}

func (service Service) startDelegatedExecution(ctx context.Context, goal sqlite.Goal) error {
	intent := "mutation"
	if strings.EqualFold(strings.TrimSpace(goal.Source), "read_only") {
		intent = "read_only"
	}
	surface := goalScopeToken(goal.Title)
	if surface == "" {
		surface = fmt.Sprintf("goal-%d", goal.ID)
	}
	_, _, _, err := service.Delegations.RunAgent(ctx, delegations.RunInput{
		ResolvedScope: cliscope.Resolve(cliscope.ResolveInput{
			ExplicitTarget: &cliscope.Target{
				ProjectKey:    "odin-core",
				SystemProject: true,
			},
		}),
		AgentKey:    "portal-delivery-agent",
		RequestedBy: "goal_runner",
		Intent:      intent,
		Inputs: map[string]string{
			"portal_track": "goal",
			"surface":      surface,
			"goal":         goalInputLabel(goal),
			"intent":       intent,
		},
	})
	return err
}

func (service Service) recordDelegationEvidence(ctx context.Context, goal sqlite.Goal, goalRunID int64) (TickGoalResult, error) {
	runID := goalRunID
	if _, err := service.Store.AddGoalEvidence(ctx, sqlite.AddGoalEvidenceParams{
		GoalID:       goal.ID,
		GoalRunID:    &runID,
		EvidenceType: "goal_runner_delegation",
		Summary:      "goal delegated to automated execution lane",
		PayloadJSON: fmt.Sprintf(
			`{"goal_id":%d,"goal_run_id":%d,"agent":"portal-delivery-agent","surface":"%s"}`,
			goal.ID,
			goalRunID,
			goalScopeToken(goal.Title),
		),
		CreatedBy: "goal_runner",
	}); err != nil {
		return TickGoalResult{}, err
	}
	return service.observe(ctx, goal, TickActionStarted, TickReasonDelegationRequested, sqlite.GoalStatusRunning, &runID)
}

func (service Service) blockGoalRunForDelegationFailure(ctx context.Context, goal sqlite.Goal, goalRunID *int64, delegateErr error) (TickGoalResult, error) {
	if _, err := service.Store.UpdateGoalRunStatus(ctx, sqlite.UpdateGoalRunStatusParams{
		GoalRunID: *goalRunID,
		Status:    sqlite.GoalRunStatusFailed,
		Summary:   fmt.Sprintf("delegation failed: %s", delegateErr),
	}); err != nil {
		return TickGoalResult{}, err
	}
	if _, err := service.Store.AddGoalBlocker(ctx, sqlite.AddGoalBlockerParams{
		GoalID:      goal.ID,
		Status:      "open",
		BlockerType: "delegation_failed",
		Summary:     fmt.Sprintf("goal delegation failed: %s", delegateErr),
		DetailsJSON: fmt.Sprintf(`{"reason":"delegation_failed","error":%q}`, delegateErr.Error()),
		CreatedBy:   "goal_runner",
	}); err != nil {
		return TickGoalResult{}, err
	}
	if _, err := service.Store.AddGoalEvidence(ctx, sqlite.AddGoalEvidenceParams{
		GoalID:       goal.ID,
		GoalRunID:    goalRunID,
		EvidenceType: "goal_runner_delegation",
		Summary:      "goal delegation failed",
		PayloadJSON:  fmt.Sprintf(`{"goal_id":%d,"goal_run_id":%d,"reason":"delegation_failed","error":%q}`, goal.ID, derefInt64(goalRunID), delegateErr.Error()),
		CreatedBy:    "goal_runner",
	}); err != nil {
		return TickGoalResult{}, err
	}
	updated, err := service.Store.TransitionGoal(ctx, sqlite.TransitionGoalParams{
		GoalID: goal.ID,
		Status: sqlite.GoalStatusBlocked,
		Actor:  "goal_runner",
		Reason: TickReasonDelegationFailed,
	})
	if err != nil {
		return TickGoalResult{}, err
	}
	return TickGoalResult{
		GoalID:         goal.ID,
		PreviousStatus: goal.Status,
		Status:         updated.Status,
		Action:         TickActionBlocked,
		Reason:         TickReasonDelegationFailed,
		GoalRunID:      goalRunID,
	}, nil
}

func goalInputLabel(goal sqlite.Goal) string {
	label := strings.TrimSpace(goal.Title)
	if label == "" {
		label = goal.Description
	}
	label = strings.TrimSpace(label)
	if label == "" {
		return fmt.Sprintf("goal-%d", goal.ID)
	}
	return fmt.Sprintf("%d-%s", goal.ID, label)
}

func goalScopeToken(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	if value == "" {
		return "goal"
	}
	parts := strings.Fields(value)
	clean := make([]string, 0, len(parts))
	for _, part := range parts {
		builder := strings.Builder{}
		for _, char := range part {
			switch {
			case char >= 'a' && char <= 'z':
				builder.WriteRune(char)
			case char >= '0' && char <= '9':
				builder.WriteRune(char)
			}
		}
		if token := builder.String(); token != "" {
			clean = append(clean, token)
		}
	}
	if len(clean) == 0 {
		return "goal"
	}
	result := strings.Join(clean, "-")
	if len(result) > 32 {
		result = result[:32]
	}
	return result
}

func derefInt64(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

func (service Service) blockRunningGoalWithoutExecutor(ctx context.Context, goal sqlite.Goal) (TickGoalResult, error) {
	var runID *int64
	activeRun, err := service.Store.GetActiveGoalRunByGoalID(ctx, goal.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return TickGoalResult{}, err
	}
	if err == nil {
		runID = &activeRun.ID
		if activeRun.NextWakeAt != nil && activeRun.NextWakeAt.After(time.Now().UTC()) {
			return service.observe(ctx, goal, TickActionSkipped, TickReasonNextWakePending, goal.Status, runID)
		}
		if _, err := service.Store.UpdateGoalRunStatus(ctx, sqlite.UpdateGoalRunStatusParams{
			GoalRunID: activeRun.ID,
			Status:    sqlite.GoalRunStatusWaitingForExternal,
			Summary:   "no executor/action available",
		}); err != nil {
			return TickGoalResult{}, err
		}
	}
	if _, err := service.Store.AddGoalBlocker(ctx, sqlite.AddGoalBlockerParams{
		GoalID:      goal.ID,
		Status:      "open",
		BlockerType: "missing_executor",
		Summary:     "no executor/action available",
		DetailsJSON: `{"reason":"no_executor"}`,
		CreatedBy:   "goal_runner",
	}); err != nil {
		return TickGoalResult{}, err
	}
	if _, err := service.Store.AddGoalEvidence(ctx, sqlite.AddGoalEvidenceParams{
		GoalID:       goal.ID,
		GoalRunID:    runID,
		EvidenceType: "goal_runner_tick",
		Summary:      "deterministic tick observed no executor/action available",
		PayloadJSON:  `{"reason":"no_executor"}`,
		CreatedBy:    "goal_runner",
	}); err != nil {
		return TickGoalResult{}, err
	}
	updated, err := service.Store.TransitionGoal(ctx, sqlite.TransitionGoalParams{
		GoalID: goal.ID,
		Status: sqlite.GoalStatusBlocked,
		Actor:  "goal_runner",
		Reason: TickReasonNoExecutor,
	})
	if err != nil {
		return TickGoalResult{}, err
	}
	return service.observe(ctx, goal, TickActionBlocked, TickReasonNoExecutor, updated.Status, runID)
}

func (service Service) observe(ctx context.Context, goal sqlite.Goal, action string, reason string, status sqlite.GoalStatus, goalRunID *int64) (TickGoalResult, error) {
	if err := service.Store.RecordGoalRunnerObserved(ctx, sqlite.RecordGoalRunnerObservedParams{
		GoalID: goal.ID,
		Action: action,
		Reason: reason,
		Actor:  "goal_runner",
	}); err != nil {
		return TickGoalResult{}, err
	}
	return TickGoalResult{
		GoalID:         goal.ID,
		PreviousStatus: goal.Status,
		Status:         status,
		Action:         action,
		Reason:         reason,
		GoalRunID:      goalRunID,
	}, nil
}
