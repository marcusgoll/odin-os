package approvals

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"odin-os/internal/adapters/web"
	"odin-os/internal/runtime/checkpoints"
	"odin-os/internal/runtime/snapshots"
	"odin-os/internal/store/sqlite"
	"odin-os/internal/tools/invocation"
)

type Service struct {
	Store            *sqlite.Store
	Checkpoints      checkpoints.Service
	Invocation       invocation.Service
	SnapshotRecorder *snapshots.Recorder
}

type ResolverSupport string

const (
	ResolverSupported   ResolverSupport = "supported"
	ResolverUnsupported ResolverSupport = "unsupported"
)

var ErrUnsupportedResolver = errors.New("unsupported approval resolver")
var ErrStaleApproval = errors.New("stale approval")

type UnsupportedResolverError struct {
	ApprovalID int64
}

func (err UnsupportedResolverError) Error() string {
	return fmt.Sprintf("approval %d has no supported resolver/continuation contract", err.ApprovalID)
}

func (err UnsupportedResolverError) Unwrap() error {
	return ErrUnsupportedResolver
}

type ResolveParams struct {
	ApprovalID int64
	Action     string
	DecisionBy string
	Reason     string
}

type Detail struct {
	Approval         sqlite.Approval
	Task             sqlite.Task
	ResumeState      *checkpoints.ResumeState
	ResolverSupport  ResolverSupport
	ContinuationKind string
}

type ResolveResult struct {
	Approval         sqlite.Approval
	SubmitRun        *sqlite.Run
	ResolverSupport  ResolverSupport
	ContinuationKind string
}

type Receipt struct {
	Line    string
	Summary string
}

func (service Service) Detail(ctx context.Context, approvalID int64) (Detail, error) {
	if service.Store == nil {
		return Detail{}, fmt.Errorf("approval store is required")
	}
	if approvalID <= 0 {
		return Detail{}, fmt.Errorf("approval id must be positive")
	}

	approval, err := service.Store.GetApproval(ctx, approvalID)
	if err != nil {
		return Detail{}, err
	}
	task, err := service.Store.GetTask(ctx, approval.TaskID)
	if err != nil {
		return Detail{}, err
	}

	resumeState, err := service.resumeState(ctx, task.ProjectID, task.ID)
	if err != nil {
		return Detail{}, err
	}

	support := ResolverUnsupported
	if resumeState != nil && isPreparedTransfer(*resumeState) {
		support = ResolverSupported
	}
	if isTaskBackedApproval(approval, task) {
		support = ResolverSupported
	}
	continuationKind := ""
	if isTaskBackedApproval(approval, task) {
		if _, err := service.Store.GetBrowserMutationRequestByApproval(ctx, approval.ID); err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				return Detail{}, err
			}
		} else {
			continuationKind = "browser_mutation"
		}
	}

	return Detail{
		Approval:         approval,
		Task:             task,
		ResumeState:      resumeState,
		ResolverSupport:  support,
		ContinuationKind: continuationKind,
	}, nil
}

func (service Service) Resolve(ctx context.Context, params ResolveParams) (ResolveResult, error) {
	if service.Store == nil {
		return ResolveResult{}, fmt.Errorf("approval store is required")
	}
	if params.ApprovalID <= 0 {
		return ResolveResult{}, fmt.Errorf("approval id must be positive")
	}
	if strings.TrimSpace(params.DecisionBy) == "" {
		return ResolveResult{}, fmt.Errorf("decision maker is required")
	}
	if strings.TrimSpace(params.Reason) == "" {
		return ResolveResult{}, fmt.Errorf("reason is required")
	}

	action := strings.ToLower(strings.TrimSpace(params.Action))
	status, err := resolutionStatusForAction(action)
	if err != nil {
		return ResolveResult{}, err
	}

	detail, err := service.Detail(ctx, params.ApprovalID)
	if err != nil {
		return ResolveResult{}, err
	}
	current := detail.Approval
	if current.Status != "pending" {
		if current.Status == status {
			return ResolveResult{
				Approval:        current,
				ResolverSupport: detail.ResolverSupport,
			}, nil
		}
		return ResolveResult{}, fmt.Errorf("approval %d is %s, want pending", params.ApprovalID, current.Status)
	}
	if detail.ResolverSupport != ResolverSupported {
		return ResolveResult{
			Approval:        current,
			ResolverSupport: detail.ResolverSupport,
		}, UnsupportedResolverError{ApprovalID: current.ID}
	}
	if action == "approve" {
		if err := service.rejectStaleApproval(ctx, current); err != nil {
			return ResolveResult{}, err
		}
	}

	approval, err := service.Store.ResolveApproval(ctx, sqlite.ResolveApprovalParams{
		ApprovalID: params.ApprovalID,
		Status:     status,
		DecisionBy: strings.TrimSpace(params.DecisionBy),
		Reason:     strings.TrimSpace(params.Reason),
	})
	if err != nil {
		return ResolveResult{}, err
	}

	if service.SnapshotRecorder != nil && service.SnapshotRecorder.Store != nil {
		_ = service.recordApprovalSnapshot(ctx, approval, detail.Task, action)
	}

	result := ResolveResult{
		Approval:        approval,
		ResolverSupport: detail.ResolverSupport,
	}
	if action != "approve" {
		blockingReason := "operator_denied"
		summary := "approval denied"
		if action == "clarify" {
			blockingReason = "clarification_requested"
			summary = "approval clarification requested"
		}
		if _, err := service.Store.UpdateTaskStatus(ctx, sqlite.UpdateTaskStatusParams{
			TaskID:         detail.Task.ID,
			Status:         "blocked",
			Summary:        summary,
			TerminalReason: blockingReason,
		}); err != nil {
			return ResolveResult{}, err
		}
		if _, err := service.Store.BlockTask(ctx, sqlite.BlockTaskParams{
			TaskID: detail.Task.ID,
			Reason: blockingReason,
		}); err != nil {
			return ResolveResult{}, err
		}
		if detail.ResumeState != nil && detail.ResumeState.Trigger == checkpoints.TriggerApprovalWait {
			if _, err := service.checkpointService().SealWakePacket(ctx, checkpoints.SealWakePacketParams{
				PacketID:          detail.ResumeState.WakePacketID,
				BlockingReason:    blockingReason,
				LastCompletedStep: summary,
			}); err != nil {
				return ResolveResult{}, err
			}
		}
		return result, nil
	}

	if detail.ResumeState == nil || !isPreparedTransfer(*detail.ResumeState) {
		if isTaskBackedApproval(current, detail.Task) {
			if _, err := service.Store.GetBrowserMutationRequestByApproval(ctx, approval.ID); err != nil {
				if !errors.Is(err, sql.ErrNoRows) {
					return ResolveResult{}, err
				}
				if _, err := service.Store.RequeueTaskAt(ctx, sqlite.RequeueTaskAtParams{TaskID: detail.Task.ID, NextEligibleAt: time.Now().UTC()}); err != nil {
					return ResolveResult{}, err
				}
			} else {
				result.ContinuationKind = "browser_mutation"
			}
		}
		return result, nil
	}
	result, err = service.resumePreparedTransfer(ctx, detail.Task, approval, *detail.ResumeState)
	if err != nil {
		return ResolveResult{}, err
	}
	result.ResolverSupport = detail.ResolverSupport
	return result, nil
}

func (service Service) rejectStaleApproval(ctx context.Context, approval sqlite.Approval) error {
	if strings.TrimSpace(approval.PolicySnapshotHash) == "" && strings.TrimSpace(approval.RuntimeSnapshotHash) == "" {
		return nil
	}
	policySnapshotHash, runtimeSnapshotHash, err := service.Store.CurrentApprovalSnapshotHashes(ctx, approval.ID)
	if err != nil {
		return err
	}
	if approval.PolicySnapshotHash != "" && approval.PolicySnapshotHash != policySnapshotHash {
		return fmt.Errorf("%w: policy changed since approval %d was requested", ErrStaleApproval, approval.ID)
	}
	if approval.RuntimeSnapshotHash != "" && approval.RuntimeSnapshotHash != runtimeSnapshotHash {
		return fmt.Errorf("%w: runtime state changed since approval %d was requested", ErrStaleApproval, approval.ID)
	}
	return nil
}

func (service Service) checkpointService() checkpoints.Service {
	if service.Checkpoints.Store == nil {
		return checkpoints.Service{Store: service.Store}
	}
	return service.Checkpoints
}

func (service Service) resumeState(ctx context.Context, projectID int64, taskID int64) (*checkpoints.ResumeState, error) {
	state, err := service.checkpointService().LoadResumeState(ctx, projectID, taskID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &state, nil
}

func isPreparedTransfer(state checkpoints.ResumeState) bool {
	if state.Trigger != checkpoints.TriggerApprovalWait || state.RunContext == nil {
		return false
	}
	for _, tool := range state.RunContext.ToolResults {
		if tool.Key == "robinhood_transfer_prepare" {
			return true
		}
	}
	return false
}

func isTaskBackedApproval(approval sqlite.Approval, task sqlite.Task) bool {
	if approval.Status != "pending" {
		return approval.Status == "approved" || approval.Status == "denied"
	}
	return task.Status == "blocked" && task.BlockedReason == "approval_required"
}

func (service Service) resumePreparedTransfer(ctx context.Context, task sqlite.Task, approval sqlite.Approval, state checkpoints.ResumeState) (ResolveResult, error) {
	attempt, err := service.nextRunAttempt(ctx, approval.TaskID)
	if err != nil {
		return ResolveResult{}, err
	}

	submitRun, err := service.Store.StartRun(ctx, sqlite.StartRunParams{
		TaskID:   approval.TaskID,
		Executor: "robinhood_transfer_submit",
		Attempt:  attempt,
		Status:   "running",
	})
	if err != nil {
		return ResolveResult{}, err
	}
	if _, err := service.Store.UpdateTaskStatus(ctx, sqlite.UpdateTaskStatusParams{
		TaskID: approval.TaskID,
		Status: "running",
	}); err != nil {
		return ResolveResult{}, err
	}

	driverResult, err := service.Invocation.RobinhoodTransfer(ctx, web.RobinhoodTransferRequest{
		Input: web.RobinhoodTransferInput{
			Mode:               "submit",
			Direction:          prepareFact(state, "direction"),
			AmountUSD:          prepareFact(state, "amount_usd"),
			SourceAccount:      prepareFact(state, "source_account"),
			DestinationAccount: prepareFact(state, "destination_account"),
			Memo:               prepareFact(state, "memo"),
			ResumeFacts: map[string]string{
				"expected_review_state": prepareFact(state, "session_state"),
			},
		},
	})
	if err != nil {
		if finishErr := service.finishSubmitFailure(ctx, task.ID, submitRun.ID, "submit continuation failed", "submit invocation failed"); finishErr != nil {
			return ResolveResult{}, errors.Join(err, finishErr)
		}
		return ResolveResult{}, err
	}

	if _, err := service.Store.RecordRunArtifact(ctx, sqlite.RecordRunArtifactParams{
		RunID:        submitRun.ID,
		ArtifactType: "driver_result",
		Summary:      driverResult.Summary,
		DetailsJSON:  driverResult.RawOutput,
	}); err != nil {
		return ResolveResult{}, err
	}

	sessionState := artifactString(driverResult.Artifacts, "session_state")
	submitToolResult := checkpoints.ToolResult{
		Key:     "robinhood_transfer_submit",
		Summary: driverResult.Summary,
		Facts: map[string]string{
			"approval_id":   fmt.Sprintf("%d", approval.ID),
			"run_id":        fmt.Sprintf("%d", submitRun.ID),
			"session_state": sessionState,
		},
	}
	if prior := artifactString(driverResult.Artifacts, "prior_session_state"); prior != "" {
		submitToolResult.Facts["prior_session_state"] = prior
	}

	switch sessionState {
	case "submitted":
		if _, err := service.Store.FinishRun(ctx, sqlite.FinishRunParams{
			RunID:   submitRun.ID,
			Status:  "completed",
			Summary: driverResult.Summary,
		}); err != nil {
			return ResolveResult{}, err
		}
		if _, err := service.Store.UpdateTaskStatus(ctx, sqlite.UpdateTaskStatusParams{
			TaskID:  task.ID,
			Status:  "completed",
			Summary: driverResult.Summary,
		}); err != nil {
			return ResolveResult{}, err
		}
		if _, err := service.checkpointService().Compact(ctx, checkpoints.CompactParams{
			TaskID:                 task.ID,
			RunID:                  &submitRun.ID,
			Trigger:                checkpoints.TriggerCompletion,
			CheckpointKey:          fmt.Sprintf("approval-%d-submit-%d", approval.ID, submitRun.ID),
			Objective:              state.Objective,
			TaskStatus:             "completed",
			LastCompletedStep:      driverResult.Summary,
			Constraints:            append([]string(nil), state.Constraints...),
			SelectedCapabilities:   append([]string(nil), state.Capabilities...),
			ManifestSummary:        projectManifestSummary(state),
			PolicySummary:          projectPolicySummary(state),
			OpenTaskSummary:        projectOpenTaskSummary(state),
			ApprovalSummary:        fmt.Sprintf("approval %d approved", approval.ID),
			ToolResults:            append(copyToolResults(state), submitToolResult),
			SupersedesWakePacketID: &state.WakePacketID,
		}); err != nil {
			return ResolveResult{}, err
		}
	case "session_expired", "resume_verification_failed":
		if _, err := service.checkpointService().SealWakePacket(ctx, checkpoints.SealWakePacketParams{
			PacketID:          state.WakePacketID,
			BlockingReason:    "stale_context",
			LastCompletedStep: driverResult.Summary,
		}); err != nil {
			return ResolveResult{}, err
		}
		if _, err := service.Store.FinishRun(ctx, sqlite.FinishRunParams{
			RunID:          submitRun.ID,
			Status:         "failed",
			Summary:        driverResult.Summary,
			TerminalReason: sessionState,
		}); err != nil {
			return ResolveResult{}, err
		}
		if _, err := service.Store.UpdateTaskStatus(ctx, sqlite.UpdateTaskStatusParams{
			TaskID:         task.ID,
			Status:         "blocked",
			Summary:        driverResult.Summary,
			TerminalReason: "stale_context",
		}); err != nil {
			return ResolveResult{}, err
		}
	default:
		if finishErr := service.finishSubmitFailure(ctx, task.ID, submitRun.ID, "submit continuation failed", fmt.Sprintf("unsupported robinhood transfer submit session_state %q", sessionState)); finishErr != nil {
			return ResolveResult{}, finishErr
		}
		return ResolveResult{}, fmt.Errorf("unsupported robinhood transfer submit session_state %q", sessionState)
	}

	finalRun, err := service.Store.GetRun(ctx, submitRun.ID)
	if err != nil {
		return ResolveResult{}, err
	}
	submitRun = finalRun

	return ResolveResult{
		Approval:  approval,
		SubmitRun: &submitRun,
	}, nil
}

func copyToolResults(state checkpoints.ResumeState) []checkpoints.ToolResult {
	if state.RunContext == nil {
		return nil
	}
	results := make([]checkpoints.ToolResult, len(state.RunContext.ToolResults))
	copy(results, state.RunContext.ToolResults)
	return results
}

func projectManifestSummary(state checkpoints.ResumeState) string {
	if state.ProjectContext == nil {
		return ""
	}
	return state.ProjectContext.ManifestSummary
}

func projectPolicySummary(state checkpoints.ResumeState) string {
	if state.ProjectContext == nil {
		return ""
	}
	return state.ProjectContext.PolicySummary
}

func projectOpenTaskSummary(state checkpoints.ResumeState) string {
	if state.ProjectContext == nil {
		return ""
	}
	return state.ProjectContext.OpenTaskSummary
}

func prepareFact(state checkpoints.ResumeState, key string) string {
	if state.RunContext == nil {
		return ""
	}
	for _, tool := range state.RunContext.ToolResults {
		if tool.Key != "robinhood_transfer_prepare" {
			continue
		}
		return tool.Facts[key]
	}
	return ""
}

func artifactString(values map[string]any, key string) string {
	if values == nil {
		return ""
	}
	value, ok := values[key]
	if !ok {
		return ""
	}
	text, ok := value.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(text)
}

func (service Service) finishSubmitFailure(ctx context.Context, taskID int64, runID int64, summary string, terminalReason string) error {
	if _, err := service.Store.FinishRun(ctx, sqlite.FinishRunParams{
		RunID:          runID,
		Status:         "failed",
		Summary:        summary,
		TerminalReason: terminalReason,
	}); err != nil {
		return err
	}
	_, err := service.Store.UpdateTaskStatus(ctx, sqlite.UpdateTaskStatusParams{
		TaskID:         taskID,
		Status:         "failed",
		Summary:        summary,
		TerminalReason: terminalReason,
	})
	return err
}

func resolutionStatusForAction(action string) (string, error) {
	switch action {
	case "approve":
		return "approved", nil
	case "deny":
		return "denied", nil
	case "clarify":
		return "clarification_requested", nil
	default:
		return "", fmt.Errorf("unsupported approval action %q", action)
	}
}

func (service Service) nextRunAttempt(ctx context.Context, taskID int64) (int, error) {
	var attempt int
	err := service.Store.DB().QueryRowContext(ctx, `SELECT COALESCE(MAX(attempt), 0) + 1 FROM runs WHERE task_id = ?`, taskID).Scan(&attempt)
	if err != nil {
		return 0, err
	}
	return attempt, nil
}

func (service Service) recordApprovalSnapshot(ctx context.Context, approval sqlite.Approval, task sqlite.Task, action string) error {
	var workspaceID int64
	if task.WorkspaceID != nil {
		workspaceID = *task.WorkspaceID
	}
	scope := "workspace"
	scopeKey := ""
	if task.Scope != "" {
		scopeKey = task.Scope
	}
	stateJSON, _ := json.Marshal(map[string]any{
		"approval_id": approval.ID,
		"task_id":     task.ID,
		"task_key":    task.Key,
		"task_status": task.Status,
		"action":      action,
		"status":      approval.Status,
		"decision_by": approval.DecisionBy,
		"reason":      approval.Reason,
	})
	_, err := service.SnapshotRecorder.Record(ctx, snapshots.CreateParams{
		WorkspaceID: workspaceID,
		Scope:       scope,
		ScopeKey:    scopeKey,
		ObjectType:  "approval",
		ObjectID:    approval.ID,
		ObjectKey:   fmt.Sprintf("approval-%d", approval.ID),
		Kind:        "automatic",
		TriggeredBy: approval.DecisionBy,
		Summary:     fmt.Sprintf("Approval %d %s for task %s", approval.ID, approval.Status, task.Key),
		StateJSON:   string(stateJSON),
		Decision: &snapshots.DecisionInput{
			DecisionType: "approval_resolution",
			Outcome:      approval.Status,
			Reasoning:    approval.Reason,
			Actor:        approval.DecisionBy,
		},
	})
	return err
}

func FormatReceipt(result ResolveResult) (Receipt, error) {
	if result.ResolverSupport == ResolverUnsupported {
		return Receipt{
			Line:    fmt.Sprintf("approval=%d status=unsupported result=not_resolved", result.Approval.ID),
			Summary: "summary=approval has no registered resolver; inspect only",
		}, nil
	}

	switch result.Approval.Status {
	case "approved":
		line := fmt.Sprintf("approval=%d status=resolved result=approved", result.Approval.ID)
		if result.SubmitRun != nil {
			line = fmt.Sprintf("%s run=%d", line, result.SubmitRun.ID)
			return Receipt{
				Line:    line,
				Summary: "summary=approval granted; submit continuation started",
			}, nil
		}
		if result.ContinuationKind == "browser_mutation" {
			return Receipt{
				Line:    line,
				Summary: "summary=approval granted; browser continuation required",
			}, nil
		}
		return Receipt{
			Line:    line,
			Summary: "summary=approval granted; task unblocked",
		}, nil
	case "denied":
		return Receipt{
			Line:    fmt.Sprintf("approval=%d status=resolved result=denied", result.Approval.ID),
			Summary: "summary=approval denied; later retry requires fresh prepare",
		}, nil
	case "clarification_requested":
		return Receipt{
			Line:    fmt.Sprintf("approval=%d status=resolved result=clarification_requested", result.Approval.ID),
			Summary: "summary=clarification requested; work remains blocked for review",
		}, nil
	default:
		return Receipt{}, fmt.Errorf("unsupported approval status %q", result.Approval.Status)
	}
}
