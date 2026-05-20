package lifecycle

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"odin-os/internal/app/bootstrap"
	commands "odin-os/internal/cli/commands"
	browserexecutor "odin-os/internal/executors/browser"
	"odin-os/internal/runtime/browserhandoff"
	"odin-os/internal/runtime/browserprofilearchive"
	"odin-os/internal/runtime/browserprofileartifacts"
	"odin-os/internal/runtime/browserprofilekeys"
	"odin-os/internal/runtime/browserprofilematerialize"
	runtimeevents "odin-os/internal/runtime/events"
	"odin-os/internal/store/sqlite"
)

type browserRunView struct {
	Status                    string                                   `json:"status"`
	GoalID                    int64                                    `json:"goal_id"`
	TaskID                    int64                                    `json:"task_id,omitempty"`
	RunID                     int64                                    `json:"run_id,omitempty"`
	RunArtifactID             int64                                    `json:"run_artifact_id,omitempty"`
	EvidenceID                int64                                    `json:"evidence_id"`
	EvidenceType              string                                   `json:"evidence_type"`
	RiskClass                 browserexecutor.RiskClass                `json:"risk_class,omitempty"`
	ApprovalRequired          bool                                     `json:"approval_required,omitempty"`
	ApprovalID                int64                                    `json:"approval_id,omitempty"`
	MutatingActions           []string                                 `json:"mutating_actions,omitempty"`
	AdapterStatus             string                                   `json:"adapter_status,omitempty"`
	AdapterKind               string                                   `json:"adapter_kind,omitempty"`
	BrowserProofKind          string                                   `json:"browser_proof_kind,omitempty"`
	RealBrowserEvidence       bool                                     `json:"real_browser_evidence"`
	StartURLs                 []string                                 `json:"start_urls"`
	AllowedDomains            []string                                 `json:"allowed_domains"`
	MaxPages                  int                                      `json:"max_pages"`
	MaxDurationSeconds        int                                      `json:"max_duration_seconds"`
	BrowserSession            *browserexecutor.BrowserSessionReference `json:"browser_session,omitempty"`
	VisitedURLs               []string                                 `json:"visited_urls,omitempty"`
	PageResults               []browserexecutor.PageResult             `json:"page_results,omitempty"`
	ExtractedTextSummary      string                                   `json:"extracted_text_summary,omitempty"`
	Screenshots               []string                                 `json:"screenshots,omitempty"`
	ScreenshotMetadata        []browserexecutor.ScreenshotMetadata     `json:"screenshot_metadata,omitempty"`
	SelectedLinks             []browserexecutor.SelectedLink           `json:"selected_links,omitempty"`
	DownloadedFiles           []browserexecutor.DownloadedFileMetadata `json:"downloaded_files,omitempty"`
	FormStateSummary          string                                   `json:"form_state_summary,omitempty"`
	BrowserErrorRecoveryNotes []string                                 `json:"browser_error_recovery_notes,omitempty"`
	Confidence                string                                   `json:"confidence,omitempty"`
	Limitations               []string                                 `json:"limitations,omitempty"`
	ActionLog                 []string                                 `json:"action_log,omitempty"`
	ErrorCode                 string                                   `json:"error_code,omitempty"`
	ErrorMessage              string                                   `json:"error_message,omitempty"`
}

type browserMutationContinuationView struct {
	Status             string         `json:"status"`
	ApprovalID         int64          `json:"approval_id"`
	TaskID             int64          `json:"task_id"`
	RunID              int64          `json:"run_id"`
	RunArtifactID      int64          `json:"run_artifact_id"`
	EvidenceType       string         `json:"evidence_type"`
	ActionKind         string         `json:"action_kind"`
	PayloadHash        string         `json:"payload_hash"`
	AllowedDomains     []string       `json:"allowed_domains"`
	StartURL           string         `json:"start_url"`
	BrowserSessionID   int64          `json:"browser_session_id,omitempty"`
	AdapterStatus      string         `json:"adapter_status"`
	AdapterKind        string         `json:"adapter_kind"`
	FinalURL           string         `json:"final_url,omitempty"`
	InterventionReason string         `json:"intervention_reason,omitempty"`
	Evidence           map[string]any `json:"evidence,omitempty"`
	ErrorCode          string         `json:"error_code,omitempty"`
	ErrorMessage       string         `json:"error_message,omitempty"`
}

type browserSessionEnvelope struct {
	Session browserSessionView `json:"session"`
}

type browserSessionListView struct {
	Sessions []browserSessionView `json:"sessions"`
}

type browserSessionLoginRequestEnvelope struct {
	LoginRequest browserSessionLoginRequestView `json:"login_request"`
}

type browserSessionLoginRequestListView struct {
	LoginRequests []browserSessionLoginRequestView `json:"login_requests"`
}

type browserSessionHandoffEnvelope struct {
	Handoff browserSessionHandoffView `json:"handoff"`
}

type browserSessionProofEnvelope struct {
	Proof runtimeevents.BrowserSessionProofPayload `json:"proof"`
}

type browserSessionRunnerEnvelope struct {
	Runner browserSessionRunnerView `json:"runner"`
}

type browserSessionRunnerListView struct {
	Runners []browserSessionRunnerView `json:"runners"`
}

type browserSessionRunnerPlanEnvelope struct {
	Plan browserSessionRunnerPlanView `json:"plan"`
}

type browserSessionXBioApplyEnvelope struct {
	Result browserSessionXBioApplyView `json:"result"`
}

type browserSessionXBioApplyView struct {
	Status              string `json:"status"`
	TaskID              int64  `json:"task_id"`
	RunID               int64  `json:"run_id"`
	RunArtifactID       int64  `json:"run_artifact_id"`
	ApprovalID          int64  `json:"approval_id"`
	SessionID           int64  `json:"session_id"`
	ArtifactID          int64  `json:"artifact_id"`
	ProfilePath         string `json:"profile_path"`
	MaterializationPath string `json:"materialization_path"`
	Summary             string `json:"summary"`
	ErrorCode           string `json:"error_code,omitempty"`
	ErrorMessage        string `json:"error_message,omitempty"`
}

const (
	browserProofTitleCommandEnvVar         = "ODIN_BROWSER_PROOF_TITLE_COMMAND"
	browserProofTitleAllowedCommandsEnvVar = "ODIN_BROWSER_PROOF_TITLE_ALLOWED_COMMANDS"
	browserProofTitleTimeoutSecondsEnvVar  = "ODIN_BROWSER_PROOF_TITLE_TIMEOUT_SECONDS"
	defaultBrowserProofTitleTimeout        = 5 * time.Second
	maxBrowserProofTitleTimeout            = 30 * time.Second
)

type browserSessionProfileEnvelope struct {
	Profile browserSessionProfileView `json:"profile"`
}

type browserSessionProfileRetentionEnvelope struct {
	Retention browserSessionProfileRetentionView `json:"retention"`
}

type browserSessionProfileArtifactEnvelope struct {
	Artifact browserSessionProfileArtifactView `json:"artifact"`
}

type browserSessionProfileArtifactListView struct {
	Artifacts []browserSessionProfileArtifactView `json:"artifacts"`
}

type browserSessionProfileMaterializationEnvelope struct {
	Materialization browserSessionProfileMaterializationView `json:"materialization"`
}

type browserSessionView struct {
	ID                   int64  `json:"id"`
	Name                 string `json:"name"`
	Domain               string `json:"domain"`
	AccountHint          string `json:"account_hint,omitempty"`
	PermissionTier       string `json:"permission_tier"`
	Status               string `json:"status"`
	ProfileStoragePolicy string `json:"profile_storage_policy"`
	ProfilePath          string `json:"profile_path"`
	ProfilePathExists    bool   `json:"profile_path_exists"`
	CreatedAt            string `json:"created_at"`
	UpdatedAt            string `json:"updated_at"`
	LastVerifiedAt       string `json:"last_verified_at,omitempty"`
	ExpiresAt            string `json:"expires_at,omitempty"`
	RevokedAt            string `json:"revoked_at,omitempty"`
}

type browserSessionProfileView struct {
	SessionID         int64  `json:"session_id"`
	ProfilePath       string `json:"profile_path"`
	ProfilePathExists bool   `json:"profile_path_exists"`
	Created           bool   `json:"created"`
}

type browserSessionProfileRetentionView struct {
	DryRun    bool                                            `json:"dry_run"`
	Apply     bool                                            `json:"apply"`
	Eligible  int                                             `json:"eligible"`
	Cleaned   int                                             `json:"cleaned"`
	Failed    int                                             `json:"failed"`
	Skipped   int                                             `json:"skipped"`
	Artifacts []browserprofileartifacts.RetentionArtifactItem `json:"artifacts"`
}

type browserSessionProfileArtifactView struct {
	ID               int64  `json:"id"`
	SessionID        int64  `json:"session_id"`
	Status           string `json:"status"`
	ProfilePath      string `json:"profile_path"`
	ArtifactPath     string `json:"artifact_path"`
	EncryptionKeyRef string `json:"encryption_key_ref"`
	CreatedAt        string `json:"created_at"`
	UpdatedAt        string `json:"updated_at"`
	ExpiresAt        string `json:"expires_at,omitempty"`
	RevokedAt        string `json:"revoked_at,omitempty"`
	CleanedAt        string `json:"cleaned_at,omitempty"`
	ErrorCode        string `json:"error_code,omitempty"`
	ErrorMessage     string `json:"error_message,omitempty"`
}

type browserSessionProfileMaterializationView struct {
	ArtifactID           int64  `json:"artifact_id"`
	SessionID            int64  `json:"session_id"`
	ArtifactPath         string `json:"artifact_path"`
	MaterializationPath  string `json:"materialization_path"`
	MaterializedFilePath string `json:"materialized_file_path,omitempty"`
	ReadOnly             bool   `json:"read_only,omitempty"`
	Removed              bool   `json:"removed,omitempty"`
}

type browserSessionLoginRequestView struct {
	ID          int64   `json:"id"`
	SessionID   int64   `json:"session_id"`
	Status      string  `json:"status"`
	HandoffID   string  `json:"handoff_id"`
	HandoffURL  *string `json:"handoff_url"`
	ExpiresAt   string  `json:"expires_at"`
	CompletedAt string  `json:"completed_at,omitempty"`
	CreatedAt   string  `json:"created_at"`
	UpdatedAt   string  `json:"updated_at"`
}

type browserSessionHandoffView struct {
	HandoffID      string `json:"handoff_id"`
	LoginRequestID int64  `json:"login_request_id"`
	SessionID      int64  `json:"session_id"`
	SessionName    string `json:"session_name"`
	Domain         string `json:"domain"`
	AccountHint    string `json:"account_hint,omitempty"`
	ExpiresAt      string `json:"expires_at"`
	Status         string `json:"status"`
	AllowedActions string `json:"allowed_actions"`
}

type browserSessionRunnerView struct {
	ID                  int64   `json:"id"`
	SessionID           int64   `json:"session_id"`
	LoginRequestID      int64   `json:"login_request_id"`
	HandoffID           string  `json:"handoff_id"`
	Status              string  `json:"status"`
	RealBrowserEvidence bool    `json:"real_browser_evidence"`
	ViewerURL           *string `json:"viewer_url"`
	RunnerID            *string `json:"runner_id"`
	ProcessID           *int64  `json:"process_id"`
	BindAddr            *string `json:"bind_addr"`
	PrivateBaseURL      *string `json:"private_base_url"`
	PublicBaseURL       *string `json:"public_base_url"`
	ExpiresAt           string  `json:"expires_at"`
	StartedAt           string  `json:"started_at,omitempty"`
	ExitedAt            string  `json:"exited_at,omitempty"`
	CompletedAt         string  `json:"completed_at,omitempty"`
	CancelledAt         string  `json:"cancelled_at,omitempty"`
	CreatedAt           string  `json:"created_at"`
	UpdatedAt           string  `json:"updated_at"`
	ErrorCode           *string `json:"error_code"`
	ErrorMessage        *string `json:"error_message"`
}

type browserSessionRunnerPlanView struct {
	ID             int64                                `json:"id"`
	SessionID      int64                                `json:"session_id"`
	LoginRequestID int64                                `json:"login_request_id"`
	HandoffID      string                               `json:"handoff_id"`
	Commands       []browserhandoff.NoVNCPlannedCommand `json:"commands"`
	BindAddr       string                               `json:"bind_addr"`
	PrivateBaseURL string                               `json:"private_base_url"`
	ViewerURL      string                               `json:"viewer_url"`
	TimeoutSeconds int                                  `json:"timeout_seconds"`
}

func runBrowser(ctx context.Context, app bootstrap.App, args []string, stdout io.Writer) error {
	command, err := commands.ParseBrowser(args)
	if err != nil {
		return err
	}
	if command.Name == "help" {
		_, err := fmt.Fprintln(stdout, commands.BrowserUsage)
		return err
	}
	if command.Name == "continue" {
		return runBrowserContinue(ctx, app, command, stdout)
	}
	if command.Name == "session" {
		return runBrowserSession(ctx, app, command, stdout)
	}
	if command.TaskID > 0 {
		return runBrowserTask(ctx, app, command, stdout)
	}

	goal, err := app.Store.GetGoal(ctx, command.GoalID)
	if err != nil {
		return err
	}
	objective := strings.TrimSpace(command.Objective)
	if objective == "" {
		objective = goal.Title
	}
	result, err := browserexecutor.Service{Store: app.Store}.Run(ctx, browserexecutor.ReadOnlyTask{
		GoalID:             command.GoalID,
		WorkerMode:         command.WorkerMode,
		Objective:          objective,
		AllowedDomains:     command.AllowedDomains,
		StartURLs:          command.URLs,
		MaxPages:           command.MaxPages,
		MaxDurationSeconds: command.MaxDurationSeconds,
		EvidenceRequired:   command.EvidenceRequired,
		BrowserSessionID:   command.SessionID,
		Actions:            command.Actions,
		Target:             command.Target,
	})
	if err != nil {
		return err
	}
	view := browserRunView{
		Status:                    result.Status,
		GoalID:                    result.GoalID,
		EvidenceID:                result.EvidenceID,
		EvidenceType:              result.EvidenceType,
		AdapterStatus:             result.AdapterStatus,
		AdapterKind:               result.AdapterKind,
		BrowserProofKind:          result.BrowserProofKind,
		RealBrowserEvidence:       result.RealBrowserEvidence,
		StartURLs:                 result.StartURLs,
		AllowedDomains:            result.AllowedDomains,
		MaxPages:                  result.MaxPages,
		MaxDurationSeconds:        result.MaxDurationSeconds,
		BrowserSession:            result.BrowserSession,
		VisitedURLs:               result.VisitedURLs,
		PageResults:               result.PageResults,
		ExtractedTextSummary:      result.ExtractedTextSummary,
		Screenshots:               result.Screenshots,
		ScreenshotMetadata:        result.ScreenshotMetadata,
		SelectedLinks:             result.SelectedLinks,
		DownloadedFiles:           result.DownloadedFiles,
		FormStateSummary:          result.FormStateSummary,
		BrowserErrorRecoveryNotes: result.BrowserErrorRecoveryNotes,
		Confidence:                result.Confidence,
		Limitations:               result.Limitations,
		ActionLog:                 result.ActionLog,
		ErrorCode:                 result.ErrorCode,
		ErrorMessage:              result.ErrorMessage,
	}
	if command.JSON {
		return commands.WriteJSON(stdout, view)
	}
	_, err = fmt.Fprintf(stdout, "browser goal=%d status=%s evidence=%d type=%s\n", view.GoalID, view.Status, view.EvidenceID, view.EvidenceType)
	return err
}

func runBrowserContinue(ctx context.Context, app bootstrap.App, command commands.BrowserCommand, stdout io.Writer) error {
	result, err := browserexecutor.Service{Store: app.Store}.ContinueApprovedMutation(ctx, command.ApprovalID)
	if err != nil {
		return err
	}
	view := browserMutationContinuationView{
		Status:             result.Status,
		ApprovalID:         result.ApprovalID,
		TaskID:             result.TaskID,
		RunID:              result.RunID,
		RunArtifactID:      result.RunArtifactID,
		EvidenceType:       result.EvidenceType,
		ActionKind:         result.ActionKind,
		PayloadHash:        result.PayloadHash,
		AllowedDomains:     result.AllowedDomains,
		StartURL:           result.StartURL,
		BrowserSessionID:   result.BrowserSessionID,
		AdapterStatus:      result.AdapterStatus,
		AdapterKind:        result.AdapterKind,
		FinalURL:           result.FinalURL,
		InterventionReason: result.InterventionReason,
		Evidence:           result.Evidence,
		ErrorCode:          result.ErrorCode,
		ErrorMessage:       result.ErrorMessage,
	}
	if command.JSON {
		return commands.WriteJSON(stdout, view)
	}
	_, err = fmt.Fprintf(stdout, "browser_mutation approval=%d status=%s run=%d artifact=%d action=%s\n", view.ApprovalID, view.Status, view.RunID, view.RunArtifactID, view.ActionKind)
	return err
}

func runBrowserTask(ctx context.Context, app bootstrap.App, command commands.BrowserCommand, stdout io.Writer) error {
	service := browserexecutor.Service{Store: app.Store}
	if browserexecutor.ClassifyRisk(command.Actions) != browserexecutor.RiskClassReadOnly {
		response, err := service.RunPlugin(ctx, browserexecutor.PluginRequest{
			TaskID:             command.TaskID,
			WorkerMode:         command.WorkerMode,
			Objective:          command.Objective,
			AllowedDomains:     command.AllowedDomains,
			StartURLs:          command.URLs,
			MaxPages:           command.MaxPages,
			MaxDurationSeconds: command.MaxDurationSeconds,
			EvidenceRequired:   command.EvidenceRequired,
			BrowserSessionID:   command.SessionID,
			Actions:            command.Actions,
			RequestedBy:        "operator",
			Target:             command.Target,
		})
		view := browserRunView{
			Status:             response.Status,
			TaskID:             response.TaskID,
			RiskClass:          response.RiskClass,
			ApprovalRequired:   response.ApprovalRequired,
			ApprovalID:         response.ApprovalID,
			MutatingActions:    response.MutatingActions,
			ErrorCode:          response.ErrorCode,
			ErrorMessage:       response.ErrorMessage,
			StartURLs:          append([]string{}, command.URLs...),
			AllowedDomains:     append([]string{}, command.AllowedDomains...),
			MaxPages:           command.MaxPages,
			MaxDurationSeconds: command.MaxDurationSeconds,
		}
		if command.JSON {
			if writeErr := commands.WriteJSON(stdout, view); writeErr != nil {
				return writeErr
			}
		}
		return err
	}
	result, err := service.RunWorkEvidence(ctx, browserexecutor.WorkEvidenceTask{
		TaskID:             command.TaskID,
		WorkerMode:         command.WorkerMode,
		Objective:          browserTaskObjective(ctx, app.Store, command.TaskID, command.Objective),
		AllowedDomains:     command.AllowedDomains,
		StartURLs:          command.URLs,
		MaxPages:           command.MaxPages,
		MaxDurationSeconds: command.MaxDurationSeconds,
		EvidenceRequired:   command.EvidenceRequired,
		BrowserSessionID:   command.SessionID,
		Actions:            command.Actions,
		Target:             command.Target,
	})
	if err != nil {
		return err
	}
	view := browserRunView{
		Status:                    result.Status,
		TaskID:                    result.TaskID,
		RunID:                     result.RunID,
		RunArtifactID:             result.RunArtifactID,
		EvidenceType:              result.EvidenceType,
		AdapterStatus:             result.AdapterStatus,
		AdapterKind:               result.AdapterKind,
		BrowserProofKind:          result.BrowserProofKind,
		RealBrowserEvidence:       result.RealBrowserEvidence,
		StartURLs:                 result.StartURLs,
		AllowedDomains:            result.AllowedDomains,
		MaxPages:                  result.MaxPages,
		MaxDurationSeconds:        result.MaxDurationSeconds,
		BrowserSession:            result.BrowserSession,
		VisitedURLs:               result.VisitedURLs,
		PageResults:               result.PageResults,
		ExtractedTextSummary:      result.ExtractedTextSummary,
		Screenshots:               result.Screenshots,
		ScreenshotMetadata:        result.ScreenshotMetadata,
		SelectedLinks:             result.SelectedLinks,
		DownloadedFiles:           result.DownloadedFiles,
		FormStateSummary:          result.FormStateSummary,
		BrowserErrorRecoveryNotes: result.BrowserErrorRecoveryNotes,
		Confidence:                result.Confidence,
		Limitations:               result.Limitations,
		ActionLog:                 result.ActionLog,
		ErrorCode:                 result.ErrorCode,
		ErrorMessage:              result.ErrorMessage,
	}
	if command.JSON {
		return commands.WriteJSON(stdout, view)
	}
	_, err = fmt.Fprintf(stdout, "browser task=%d status=%s run=%d artifact=%d type=%s\n", view.TaskID, view.Status, view.RunID, view.RunArtifactID, view.EvidenceType)
	return err
}

func browserTaskObjective(ctx context.Context, store *sqlite.Store, taskID int64, explicit string) string {
	if strings.TrimSpace(explicit) != "" || store == nil || taskID <= 0 {
		return strings.TrimSpace(explicit)
	}
	task, err := store.GetTask(ctx, taskID)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(firstNonBlank(task.Title, task.Summary, task.Key))
}

func runBrowserSession(ctx context.Context, app bootstrap.App, command commands.BrowserCommand, stdout io.Writer) error {
	switch command.SessionAction {
	case "create":
		session, err := app.Store.CreateBrowserSession(ctx, sqlite.CreateBrowserSessionParams{
			Name:           command.SessionName,
			Domain:         command.SessionDomain,
			AccountHint:    command.AccountHint,
			PermissionTier: browserSessionPermissionTier(command.PermissionTier),
			ProfilePath:    command.ProfilePath,
		})
		if err != nil {
			return err
		}
		view := newBrowserSessionView(app.RuntimeRoot, session)
		if command.JSON {
			return commands.WriteJSON(stdout, browserSessionEnvelope{Session: view})
		}
		_, err = fmt.Fprintf(stdout, "browser_session=%d status=%s name=%q domain=%s\n", view.ID, view.Status, view.Name, view.Domain)
		return err
	case "list":
		sessions, err := app.Store.ListBrowserSessions(ctx, sqlite.ListBrowserSessionsParams{})
		if err != nil {
			return err
		}
		views := make([]browserSessionView, 0, len(sessions))
		for _, session := range sessions {
			views = append(views, newBrowserSessionView(app.RuntimeRoot, session))
		}
		if command.JSON {
			return commands.WriteJSON(stdout, browserSessionListView{Sessions: views})
		}
		if len(views) == 0 {
			_, err := fmt.Fprintln(stdout, "no browser sessions")
			return err
		}
		for _, view := range views {
			if _, err := fmt.Fprintf(stdout, "browser_session=%d status=%s name=%q domain=%s\n", view.ID, view.Status, view.Name, view.Domain); err != nil {
				return err
			}
		}
		return nil
	case "show":
		session, err := app.Store.GetBrowserSession(ctx, command.ID)
		if err != nil {
			return err
		}
		view := newBrowserSessionView(app.RuntimeRoot, session)
		if command.JSON {
			return commands.WriteJSON(stdout, browserSessionEnvelope{Session: view})
		}
		_, err = fmt.Fprintf(stdout, "browser_session=%d status=%s name=%q domain=%s\n", view.ID, view.Status, view.Name, view.Domain)
		return err
	case "status":
		session, err := app.Store.UpdateBrowserSessionStatus(ctx, sqlite.UpdateBrowserSessionStatusParams{
			SessionID: command.ID,
			Status:    sqlite.BrowserSessionStatus(command.Status),
			Actor:     "operator",
			Reason:    "operator updated browser session status",
		})
		if err != nil {
			return err
		}
		view := newBrowserSessionView(app.RuntimeRoot, session)
		if command.JSON {
			return commands.WriteJSON(stdout, browserSessionEnvelope{Session: view})
		}
		_, err = fmt.Fprintf(stdout, "browser_session=%d status=%s name=%q domain=%s\n", view.ID, view.Status, view.Name, view.Domain)
		return err
	case "revoke":
		session, err := app.Store.RevokeBrowserSession(ctx, sqlite.RevokeBrowserSessionParams{
			SessionID: command.ID,
			Actor:     "operator",
			Reason:    "operator revoked browser session metadata",
		})
		if err != nil {
			return err
		}
		view := newBrowserSessionView(app.RuntimeRoot, session)
		if command.JSON {
			return commands.WriteJSON(stdout, browserSessionEnvelope{Session: view})
		}
		_, err = fmt.Fprintf(stdout, "browser_session=%d status=%s name=%q domain=%s\n", view.ID, view.Status, view.Name, view.Domain)
		return err
	case "verify":
		session, _, err := app.Store.VerifyBrowserSession(ctx, sqlite.VerifyBrowserSessionParams{
			SessionID:      command.ID,
			LoginRequestID: command.LoginRequestID,
			Actor:          "operator",
			Reason:         "operator manually verified browser session metadata",
		})
		if err != nil {
			return err
		}
		view := newBrowserSessionView(app.RuntimeRoot, session)
		if command.JSON {
			return commands.WriteJSON(stdout, browserSessionEnvelope{Session: view})
		}
		_, err = fmt.Fprintf(stdout, "browser_session=%d status=%s name=%q domain=%s\n", view.ID, view.Status, view.Name, view.Domain)
		return err
	case "prepare-profile":
		session, err := app.Store.GetBrowserSession(ctx, command.ID)
		if err != nil {
			return err
		}
		view, err := prepareBrowserSessionProfile(ctx, app, session)
		if err != nil {
			return err
		}
		if command.JSON {
			return commands.WriteJSON(stdout, browserSessionProfileEnvelope{Profile: view})
		}
		_, err = fmt.Fprintf(stdout, "browser_session_profile=%d path=%s exists=%t created=%t\n", view.SessionID, view.ProfilePath, view.ProfilePathExists, view.Created)
		return err
	case "login-request":
		handoffBaseURL := strings.TrimSpace(command.HandoffBaseURL)
		if handoffBaseURL == "" {
			handoffBaseURL = strings.TrimSpace(os.Getenv("ODIN_BROWSER_HANDOFF_BASE_URL"))
		}
		request, err := app.Store.CreateBrowserSessionLoginRequest(ctx, sqlite.CreateBrowserSessionLoginRequestParams{
			SessionID:      command.ID,
			HandoffBaseURL: handoffBaseURL,
			ExpiresAt:      time.Now().UTC().Add(10 * time.Minute),
		})
		if err != nil {
			return err
		}
		view := newBrowserSessionLoginRequestView(request)
		if command.JSON {
			return commands.WriteJSON(stdout, browserSessionLoginRequestEnvelope{LoginRequest: view})
		}
		_, err = fmt.Fprintf(stdout, "browser_session_login_request=%d session=%d status=%s\n", view.ID, view.SessionID, view.Status)
		return err
	case "login-requests":
		requests, err := app.Store.ListBrowserSessionLoginRequests(ctx, sqlite.ListBrowserSessionLoginRequestsParams{SessionID: command.ID})
		if err != nil {
			return err
		}
		views := make([]browserSessionLoginRequestView, 0, len(requests))
		for _, request := range requests {
			views = append(views, newBrowserSessionLoginRequestView(request))
		}
		if command.JSON {
			return commands.WriteJSON(stdout, browserSessionLoginRequestListView{LoginRequests: views})
		}
		if len(views) == 0 {
			_, err := fmt.Fprintln(stdout, "no browser session login requests")
			return err
		}
		for _, view := range views {
			if _, err := fmt.Fprintf(stdout, "browser_session_login_request=%d session=%d status=%s\n", view.ID, view.SessionID, view.Status); err != nil {
				return err
			}
		}
		return nil
	case "prove":
		proof, err := proveBrowserSession(ctx, app, command)
		if command.JSON {
			if writeErr := commands.WriteJSON(stdout, browserSessionProofEnvelope{Proof: proof}); writeErr != nil {
				return writeErr
			}
		} else {
			if _, writeErr := fmt.Fprintf(stdout, "browser_session_proof session=%d status=%s url=%s checks=%d\n", proof.SessionID, proof.Status, proof.URL, len(proof.Checks)); writeErr != nil {
				return writeErr
			}
		}
		if err != nil {
			return err
		}
		if proof.Status != "passed" {
			return fmt.Errorf("browser session proof failed")
		}
		return nil
	case "apply-x-bio":
		result, err := applyXBioChange(ctx, app, command)
		if command.JSON {
			if writeErr := commands.WriteJSON(stdout, browserSessionXBioApplyEnvelope{Result: result}); writeErr != nil {
				return writeErr
			}
		} else {
			if _, writeErr := fmt.Fprintf(stdout, "browser_session_apply_x_bio task=%d run=%d status=%s artifact=%d\n", result.TaskID, result.RunID, result.Status, result.RunArtifactID); writeErr != nil {
				return writeErr
			}
		}
		return err
	case "handoff":
		handoff, err := app.Store.GetBrowserSessionLoginHandoff(ctx, command.HandoffID)
		if err != nil {
			return err
		}
		view := newBrowserSessionHandoffView(handoff)
		if command.JSON {
			return commands.WriteJSON(stdout, browserSessionHandoffEnvelope{Handoff: view})
		}
		_, err = fmt.Fprintf(stdout, "browser_session_handoff=%s login_request=%d session=%d status=%s allowed_actions=%s\n", view.HandoffID, view.LoginRequestID, view.SessionID, view.Status, view.AllowedActions)
		return err
	case "runner":
		return runBrowserSessionRunner(ctx, app, command, stdout)
	case "profile":
		return runBrowserSessionProfile(ctx, app, command, stdout)
	default:
		return fmt.Errorf(commands.BrowserUsage)
	}
}

type xBioDriverResponse struct {
	Status    string         `json:"status"`
	ToolKey   string         `json:"tool_key"`
	Summary   string         `json:"summary"`
	Artifacts map[string]any `json:"artifacts"`
}

func applyXBioChange(ctx context.Context, app bootstrap.App, command commands.BrowserCommand) (browserSessionXBioApplyView, error) {
	view := browserSessionXBioApplyView{
		Status:     "failed",
		TaskID:     command.TaskID,
		ApprovalID: command.ApprovalID,
		SessionID:  command.ID,
	}
	session, err := app.Store.GetBrowserSession(ctx, command.ID)
	if err != nil {
		return view, err
	}
	view.ProfilePath = session.ProfilePath
	if session.Status != sqlite.BrowserSessionStatusVerified {
		return view, fmt.Errorf("browser session %d must be verified before X bio mutation; status=%s", session.ID, session.Status)
	}
	if !isXBrowserSessionDomain(session.Domain) {
		return view, fmt.Errorf("browser session %d domain %q is not an X domain", session.ID, session.Domain)
	}
	targetURL := strings.TrimSpace(command.URL)
	if targetURL == "" {
		targetURL = "https://x.com/settings/profile"
	}
	hostAllowed, hostEvidence := browserSessionProofURLMatchesDomain(targetURL, session.Domain)
	if !hostAllowed {
		return view, fmt.Errorf("X bio URL does not match browser session domain: %s", hostEvidence)
	}
	approval, err := app.Store.GetApproval(ctx, command.ApprovalID)
	if err != nil {
		return view, err
	}
	if approval.TaskID != command.TaskID {
		return view, fmt.Errorf("approval %d belongs to task %d, not task %d", approval.ID, approval.TaskID, command.TaskID)
	}
	if approval.Status != "approved" {
		return view, fmt.Errorf("approval %d must be approved before X bio mutation; status=%s", approval.ID, approval.Status)
	}
	task, err := app.Store.GetTask(ctx, command.TaskID)
	if err != nil {
		return view, err
	}
	if task.Status == "completed" {
		return view, fmt.Errorf("task %d is already %s", task.ID, task.Status)
	}
	artifacts, err := app.Store.ListBrowserEncryptedProfileArtifacts(ctx, sqlite.ListBrowserEncryptedProfileArtifactsParams{
		SessionID: session.ID,
		Status:    sqlite.BrowserEncryptedProfileArtifactStatusEncrypted,
	})
	if err != nil {
		return view, err
	}
	if len(artifacts) == 0 {
		return view, fmt.Errorf("encrypted browser profile artifact is required before X bio mutation")
	}
	artifact := artifacts[len(artifacts)-1]
	view.ArtifactID = artifact.ID
	attempt, err := nextBrowserMutationAttempt(ctx, app.Store, task.ID)
	if err != nil {
		return view, err
	}
	run, err := app.Store.StartRun(ctx, sqlite.StartRunParams{
		TaskID:     task.ID,
		Executor:   "browser_x_bio",
		Attempt:    attempt,
		Status:     "running",
		TaskStatus: "running",
	})
	if err != nil {
		return view, err
	}
	view.RunID = run.ID
	materializationPath := filepath.ToSlash(filepath.Join("runtime", "browser-profile-materializations", fmt.Sprintf("x-bio-task-%d-run-%d-artifact-%d", task.ID, run.ID, artifact.ID)))
	materialized, err := browserprofilematerialize.MaterializeDirectory(ctx, browserprofilematerialize.Params{
		Store:       app.Store,
		ODINRoot:    app.RuntimeRoot,
		Artifact:    artifact,
		TargetDir:   filepath.Join(app.RuntimeRoot, filepath.FromSlash(materializationPath)),
		KeyProvider: browserprofilekeys.LoadFromEnv,
		Actor:       "browser_x_bio",
		Reason:      "materialize encrypted profile for approved X bio mutation",
	})
	if err != nil {
		return view, finishXBioRun(ctx, app, run.ID, "failed", "X bio profile materialization failed", "profile_materialization_failed", err.Error(), "")
	}
	view.MaterializationPath = materialized.MaterializationPath
	driverResponse, driverErr := runXBioDriver(ctx, app, targetURL, strings.TrimSpace(command.Bio), materialized.MaterializationPath, task.ID, run.ID, approval.ID)
	details, marshalErr := json.Marshal(map[string]any{
		"executor":               "browser_x_bio",
		"task_id":                task.ID,
		"run_id":                 run.ID,
		"approval_id":            approval.ID,
		"session_id":             session.ID,
		"artifact_id":            artifact.ID,
		"target_url":             targetURL,
		"materialization_path":   materialized.MaterializationPath,
		"driver_status":          driverResponse.Status,
		"driver_tool_key":        driverResponse.ToolKey,
		"driver_summary":         driverResponse.Summary,
		"driver_artifacts":       driverResponse.Artifacts,
		"mutation_approved":      true,
		"external_mutation_kind": "x_profile_bio",
	})
	if marshalErr != nil {
		return view, marshalErr
	}
	summary := strings.TrimSpace(driverResponse.Summary)
	if summary == "" {
		summary = "Applied approved X bio change through Browser Control."
	}
	artifactRow, err := app.Store.RecordRunArtifact(ctx, sqlite.RecordRunArtifactParams{
		RunID:        run.ID,
		ArtifactType: "browser_x_bio",
		Summary:      summary,
		DetailsJSON:  string(details),
	})
	if err != nil {
		return view, err
	}
	view.RunArtifactID = artifactRow.ID
	artifactsJSON := fmt.Sprintf(`[{"type":"browser_x_bio","run_artifact_id":%d,"summary":%q}]`, artifactRow.ID, artifactRow.Summary)
	if driverErr != nil || driverResponse.Status != "completed" {
		errorMessage := ""
		if driverErr != nil {
			errorMessage = driverErr.Error()
		} else {
			errorMessage = summary
		}
		return view, finishXBioRun(ctx, app, run.ID, "failed", summary, "x_bio_mutation_failed", errorMessage, artifactsJSON)
	}
	finishedTask, _, err := app.Store.FinishRunAndSetTaskStatus(ctx, sqlite.FinishRunAndSetTaskStatusParams{
		RunID:          run.ID,
		RunStatus:      "completed",
		TaskStatus:     "completed",
		Summary:        summary,
		TerminalReason: "x_bio_mutation_completed",
		ArtifactsJSON:  artifactsJSON,
	})
	if err != nil {
		return view, err
	}
	_ = finishedTask
	view.Status = "completed"
	view.Summary = summary
	return view, nil
}

func finishXBioRun(ctx context.Context, app bootstrap.App, runID int64, status string, summary string, code string, message string, artifactsJSON string) error {
	taskStatus := "failed"
	if status == "completed" {
		taskStatus = "completed"
	}
	_, _, err := app.Store.FinishRunAndSetTaskStatus(ctx, sqlite.FinishRunAndSetTaskStatusParams{
		RunID:          runID,
		RunStatus:      status,
		TaskStatus:     taskStatus,
		Summary:        summary,
		TerminalReason: code,
		ArtifactsJSON:  artifactsJSON,
	})
	if err != nil {
		return err
	}
	return fmt.Errorf("%s: %s", code, message)
}

func runXBioDriver(ctx context.Context, app bootstrap.App, targetURL string, bio string, materializationPath string, taskID int64, runID int64, approvalID int64) (xBioDriverResponse, error) {
	driverPath, err := xBioDriverPath(app)
	if err != nil {
		return xBioDriverResponse{}, err
	}
	payload, err := json.Marshal(map[string]any{
		"tool_key": "browser_x_profile_bio_update",
		"input": map[string]any{
			"target_url":  targetURL,
			"bio":         bio,
			"label":       fmt.Sprintf("task-%d-x-bio", taskID),
			"task_id":     taskID,
			"run_id":      runID,
			"approval_id": approvalID,
		},
	})
	if err != nil {
		return xBioDriverResponse{}, err
	}
	cmd := exec.CommandContext(ctx, driverPath)
	cmd.Stdin = strings.NewReader(string(payload))
	cmd.Env = append(os.Environ(),
		"ODIN_ROOT="+app.RuntimeRoot,
		"ODIN_DIR="+app.RuntimeRoot,
		"ODIN_CHROME_PROFILE_DIR="+filepath.Join(app.RuntimeRoot, filepath.FromSlash(materializationPath)),
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return xBioDriverResponse{}, fmt.Errorf("X bio driver failed: %w: %s", err, strings.TrimSpace(string(output)))
	}
	var response xBioDriverResponse
	if decodeErr := json.Unmarshal(output, &response); decodeErr != nil {
		return xBioDriverResponse{}, fmt.Errorf("decode X bio driver response: %w: %s", decodeErr, strings.TrimSpace(string(output)))
	}
	return response, nil
}

func xBioDriverPath(app bootstrap.App) (string, error) {
	commandPath := filepath.Clean(strings.TrimSpace(os.Getenv("ODIN_X_BIO_DRIVER")))
	if commandPath == "." || commandPath == "" {
		commandPath = filepath.Join(app.RepoRoot, "scripts", "drivers", "huginn-x-profile-bio-update.sh")
	}
	if !filepath.IsAbs(commandPath) {
		return commandPath, fmt.Errorf("ODIN_X_BIO_DRIVER must be an absolute path")
	}
	allowed := os.Getenv("ODIN_X_BIO_ALLOWED_DRIVERS")
	if strings.TrimSpace(allowed) == "" {
		allowed = commandPath
	}
	if !browserProofCommandAllowlisted(commandPath, allowed) {
		return commandPath, fmt.Errorf("X bio driver %s must be listed in ODIN_X_BIO_ALLOWED_DRIVERS", commandPath)
	}
	info, err := os.Stat(commandPath)
	if err != nil {
		return commandPath, fmt.Errorf("X bio driver stat: %w", err)
	}
	if info.IsDir() || info.Mode().Perm()&0o111 == 0 {
		return commandPath, fmt.Errorf("X bio driver must be executable")
	}
	return commandPath, nil
}

func nextBrowserMutationAttempt(ctx context.Context, store *sqlite.Store, taskID int64) (int, error) {
	var attempt int
	if err := store.DB().QueryRowContext(ctx, `SELECT COALESCE(MAX(attempt), 0) + 1 FROM runs WHERE task_id = ?`, taskID).Scan(&attempt); err != nil {
		return 0, err
	}
	return attempt, nil
}

func isXBrowserSessionDomain(domain string) bool {
	switch strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), ".")) {
	case "x.com", "www.x.com", "twitter.com", "www.twitter.com":
		return true
	default:
		return false
	}
}

func proveBrowserSession(ctx context.Context, app bootstrap.App, command commands.BrowserCommand) (runtimeevents.BrowserSessionProofPayload, error) {
	now := time.Now().UTC()
	proof := runtimeevents.BrowserSessionProofPayload{
		SessionID:     command.ID,
		Status:        "failed",
		URL:           strings.TrimSpace(command.URL),
		ExpectedTitle: strings.TrimSpace(command.ExpectedTitle),
		RecordedAt:    now.Format(time.RFC3339Nano),
	}
	addCheck := func(name string, ok bool, evidence string) {
		status := "failed"
		if ok {
			status = "passed"
		}
		proof.Checks = append(proof.Checks, runtimeevents.BrowserSessionProofCheck{
			Name:     name,
			Status:   status,
			Evidence: strings.TrimSpace(evidence),
		})
	}

	session, err := app.Store.GetBrowserSession(ctx, command.ID)
	if err != nil {
		addCheck("session_found", false, err.Error())
		return proof, err
	}
	recorded := false
	defer func() {
		if !recorded {
			_ = app.Store.RecordBrowserSessionProof(context.Background(), sqlite.RecordBrowserSessionProofParams{
				SessionID: session.ID,
				Payload:   proof,
			})
		}
	}()
	addCheck("session_found", true, fmt.Sprintf("status=%s domain=%s", session.Status, session.Domain))
	hostAllowed, hostEvidence := browserSessionProofURLMatchesDomain(proof.URL, session.Domain)
	addCheck("url_matches_session_domain", hostAllowed, hostEvidence)
	if !hostAllowed {
		return proof, fmt.Errorf("proof URL does not match browser session domain: %s", hostEvidence)
	}
	if session.Status == sqlite.BrowserSessionStatusRevoked {
		addCheck("session_not_revoked", false, "session is revoked")
		return proof, fmt.Errorf("revoked browser session cannot be proven")
	}
	addCheck("session_not_revoked", true, string(session.Status))
	titleCommandPath, err := browserProofTitleCommandPath()
	if err != nil {
		addCheck("title_probe_configured", false, err.Error())
		return proof, err
	}
	addCheck("title_probe_configured", true, titleCommandPath)

	artifacts, err := app.Store.ListBrowserEncryptedProfileArtifacts(ctx, sqlite.ListBrowserEncryptedProfileArtifactsParams{
		SessionID: session.ID,
		Status:    sqlite.BrowserEncryptedProfileArtifactStatusEncrypted,
	})
	if err != nil {
		addCheck("encrypted_profile_available", false, err.Error())
		return proof, err
	}
	if len(artifacts) == 0 {
		addCheck("encrypted_profile_available", false, "no encrypted profile artifact found")
		return proof, fmt.Errorf("encrypted browser profile artifact is required before proof")
	}
	artifact := artifacts[len(artifacts)-1]
	proof.ArtifactID = artifact.ID
	addCheck("encrypted_profile_available", true, fmt.Sprintf("artifact=%d path=%s", artifact.ID, artifact.EncryptedArtifactPath))

	handoffBaseURL := strings.TrimSpace(os.Getenv("ODIN_BROWSER_HANDOFF_BASE_URL"))
	loginRequest, err := app.Store.CreateBrowserSessionLoginRequest(ctx, sqlite.CreateBrowserSessionLoginRequestParams{
		SessionID:      session.ID,
		HandoffBaseURL: handoffBaseURL,
		ExpiresAt:      now.Add(10 * time.Minute),
	})
	if err != nil {
		addCheck("login_request_created", false, err.Error())
		return proof, err
	}
	proof.LoginRequestID = loginRequest.ID
	proof.HandoffID = loginRequest.HandoffID
	addCheck("login_request_created", true, fmt.Sprintf("login_request=%d handoff=%s", loginRequest.ID, loginRequest.HandoffID))

	runner, err := app.Store.CreateBrowserHandoffRunner(ctx, sqlite.CreateBrowserHandoffRunnerParams{
		SessionID:      loginRequest.SessionID,
		LoginRequestID: loginRequest.ID,
		HandoffID:      loginRequest.HandoffID,
		ExpiresAt:      loginRequest.ExpiresAt,
	})
	if err != nil {
		addCheck("runner_created", false, err.Error())
		return proof, err
	}
	proof.RunnerID = runner.ID
	addCheck("runner_created", true, fmt.Sprintf("runner=%d", runner.ID))

	started, err := startBrowserSessionRunner(ctx, app, runner.ID)
	if err != nil {
		addCheck("runner_started", false, err.Error())
		return proof, err
	}
	view := newBrowserSessionRunnerView(started)
	proof.ViewerURL = browserSessionStringPtrValue(started.ViewerURL)
	proof.BindAddr = browserSessionStringPtrValue(started.BindAddr)
	proof.PrivateBaseURL = browserSessionStringPtrValue(started.PrivateBaseURL)
	startedOK := started.Status == sqlite.BrowserHandoffRunnerStatusStarted && view.RealBrowserEvidence
	addCheck("runner_started", startedOK, fmt.Sprintf("status=%s real_browser_evidence=%t", started.Status, view.RealBrowserEvidence))
	if !startedOK {
		return proof, fmt.Errorf("browser session proof requires started real browser evidence, got status=%s real=%t", started.Status, view.RealBrowserEvidence)
	}

	materializationPath := filepath.ToSlash(filepath.Join("runtime", "browser-profile-materializations", fmt.Sprintf("runner-%d-artifact-%d", runner.ID, artifact.ID)))
	materializedAbs := filepath.Join(app.RuntimeRoot, filepath.FromSlash(materializationPath))
	if info, statErr := os.Stat(materializedAbs); statErr == nil && info.IsDir() {
		addCheck("encrypted_profile_materialized", true, materializationPath)
	} else if statErr != nil {
		addCheck("encrypted_profile_materialized", false, statErr.Error())
		return proof, fmt.Errorf("encrypted profile materialization missing at %s: %w", materializationPath, statErr)
	} else {
		addCheck("encrypted_profile_materialized", false, "materialization path is not a directory")
		return proof, fmt.Errorf("encrypted profile materialization path %s is not a directory", materializationPath)
	}

	protectedViewer := protectedBrowserProofViewerURL(loginRequest.HandoffID)
	protectedProxy := protectedBrowserProofProxyViewerURL(loginRequest.HandoffID)
	addCheck("protected_viewer_route", strings.TrimSpace(protectedViewer) != "" && strings.TrimSpace(protectedProxy) != "", fmt.Sprintf("viewer=%s proxy=%s", protectedViewer, protectedProxy))
	noDirectExposure := browserProofBindAddrIsLoopback(proof.BindAddr) && strings.TrimSpace(browserSessionStringPtrValue(started.PublicBaseURL)) == ""
	addCheck("no_direct_novnc_exposure", noDirectExposure, fmt.Sprintf("bind_addr=%s public_base_url=%s", proof.BindAddr, browserSessionStringPtrValue(started.PublicBaseURL)))
	if !noDirectExposure {
		return proof, fmt.Errorf("browser runner exposes direct noVNC boundary: bind_addr=%s public_base_url=%s", proof.BindAddr, browserSessionStringPtrValue(started.PublicBaseURL))
	}

	observedTitle, titleSource, err := runBrowserProofTitleCommand(ctx)
	proof.ObservedTitle = observedTitle
	proof.TitleSource = titleSource
	titleMatched := err == nil && strings.Contains(strings.ToLower(observedTitle), strings.ToLower(proof.ExpectedTitle))
	addCheck("expected_title_observed", titleMatched, fmt.Sprintf("expected=%q observed=%q source=%s", proof.ExpectedTitle, observedTitle, titleSource))
	if err != nil {
		return proof, err
	}
	if !titleMatched {
		return proof, fmt.Errorf("browser proof title mismatch: expected %q in %q", proof.ExpectedTitle, observedTitle)
	}
	addCheck("saved_session_login_skip", true, "expected authenticated title observed from saved profile")
	addCheck("mutation_requires_approval", true, "proof command is read-only and does not apply browser mutations")
	proof.Status = "passed"
	if err := app.Store.RecordBrowserSessionProof(ctx, sqlite.RecordBrowserSessionProofParams{
		SessionID: session.ID,
		Payload:   proof,
	}); err != nil {
		return proof, err
	}
	recorded = true
	return proof, nil
}

func browserSessionProofURLMatchesDomain(rawURL string, domain string) (bool, string) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed == nil || parsed.Hostname() == "" {
		return false, "--url must be an absolute URL"
	}
	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	expected := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	return host == expected || strings.HasSuffix(host, "."+expected), fmt.Sprintf("url_host=%s session_domain=%s", host, expected)
}

func runBrowserProofTitleCommand(ctx context.Context) (string, string, error) {
	commandPath, err := browserProofTitleCommandPath()
	if err != nil {
		return "", commandPath, err
	}
	timeout := browserProofTitleTimeout()
	childCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	output, err := exec.CommandContext(childCtx, commandPath).CombinedOutput()
	observed := strings.TrimSpace(string(output))
	if childCtx.Err() == context.DeadlineExceeded {
		return observed, commandPath, fmt.Errorf("browser proof title command timed out after %s", timeout)
	}
	if err != nil {
		return observed, commandPath, fmt.Errorf("browser proof title command failed: %w", err)
	}
	if observed == "" {
		return "", commandPath, fmt.Errorf("browser proof title command returned no title evidence")
	}
	return observed, commandPath, nil
}

func browserProofTitleCommandPath() (string, error) {
	commandPath := filepath.Clean(strings.TrimSpace(os.Getenv(browserProofTitleCommandEnvVar)))
	if commandPath == "." || commandPath == "" {
		return "", fmt.Errorf("%s is required when --expect-title is used", browserProofTitleCommandEnvVar)
	}
	if !filepath.IsAbs(commandPath) {
		return commandPath, fmt.Errorf("%s must be an absolute path", browserProofTitleCommandEnvVar)
	}
	if !browserProofCommandAllowlisted(commandPath, os.Getenv(browserProofTitleAllowedCommandsEnvVar)) {
		return commandPath, fmt.Errorf("%s must be listed in %s", browserProofTitleCommandEnvVar, browserProofTitleAllowedCommandsEnvVar)
	}
	info, err := os.Stat(commandPath)
	if err != nil {
		return commandPath, fmt.Errorf("browser proof title command stat: %w", err)
	}
	if info.IsDir() || info.Mode().Perm()&0o111 == 0 {
		return commandPath, fmt.Errorf("browser proof title command must be executable")
	}
	return commandPath, nil
}

func browserProofTitleTimeout() time.Duration {
	raw := strings.TrimSpace(os.Getenv(browserProofTitleTimeoutSecondsEnvVar))
	if raw == "" {
		return defaultBrowserProofTitleTimeout
	}
	seconds, err := time.ParseDuration(raw + "s")
	if err != nil || seconds <= 0 {
		return defaultBrowserProofTitleTimeout
	}
	if seconds > maxBrowserProofTitleTimeout {
		return maxBrowserProofTitleTimeout
	}
	return seconds
}

func browserProofCommandAllowlisted(commandPath string, rawAllowed string) bool {
	for _, candidate := range strings.Split(rawAllowed, ",") {
		candidate = filepath.Clean(strings.TrimSpace(candidate))
		if candidate == commandPath {
			return true
		}
	}
	return false
}

func browserProofBindAddrIsLoopback(bindAddr string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(bindAddr))
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	if ip != nil {
		return ip.IsLoopback()
	}
	return strings.EqualFold(host, "localhost")
}

func protectedBrowserProofViewerURL(handoffID string) string {
	return "/browser/session/handoff/viewer?handoff_id=" + url.QueryEscape(strings.TrimSpace(handoffID))
}

func protectedBrowserProofProxyViewerURL(handoffID string) string {
	return "/browser/session/handoff/viewer/proxy/?handoff_id=" + url.QueryEscape(strings.TrimSpace(handoffID))
}

func runBrowserSessionProfile(ctx context.Context, app bootstrap.App, command commands.BrowserCommand, stdout io.Writer) error {
	switch command.ProfileAction {
	case "retention":
		return runBrowserSessionProfileRetention(ctx, app, command, stdout)
	case "artifact":
		return runBrowserSessionProfileArtifact(ctx, app, command, stdout)
	default:
		return fmt.Errorf(commands.BrowserUsage)
	}
}

func runBrowserSessionProfileRetention(ctx context.Context, app bootstrap.App, command commands.BrowserCommand, stdout io.Writer) error {
	if command.RetentionAction != "cleanup" {
		return fmt.Errorf(commands.BrowserUsage)
	}
	result, err := browserprofileartifacts.Retain(ctx, browserprofileartifacts.RetentionParams{
		Store:     app.Store,
		ODINRoot:  app.RuntimeRoot,
		Now:       time.Now().UTC(),
		SessionID: command.SessionID,
		Apply:     command.Apply,
	})
	if err != nil {
		return err
	}
	view := browserSessionProfileRetentionView{
		DryRun:    result.DryRun,
		Apply:     command.Apply,
		Eligible:  result.Eligible,
		Cleaned:   result.Cleaned,
		Failed:    result.Failed,
		Skipped:   result.Skipped,
		Artifacts: result.Artifacts,
	}
	if command.JSON {
		return commands.WriteJSON(stdout, browserSessionProfileRetentionEnvelope{Retention: view})
	}
	_, err = fmt.Fprintf(stdout, "browser_session_profile_retention dry_run=%t apply=%t eligible=%d cleaned=%d failed=%d skipped=%d\n", view.DryRun, view.Apply, view.Eligible, view.Cleaned, view.Failed, view.Skipped)
	return err
}

func runBrowserSessionProfileArtifact(ctx context.Context, app bootstrap.App, command commands.BrowserCommand, stdout io.Writer) error {
	switch command.ArtifactAction {
	case "create-fixture":
		session, err := app.Store.GetBrowserSession(ctx, command.SessionID)
		if err != nil {
			return err
		}
		artifactPath, err := browserSessionFixtureArtifactPath(command.ArtifactName)
		if err != nil {
			return err
		}
		plaintext, err := readBrowserSessionFixturePlaintext(app.RuntimeRoot, command.PlaintextFile)
		if err != nil {
			return err
		}
		artifact, err := browserprofileartifacts.Write(ctx, browserprofileartifacts.Params{
			Store:        app.Store,
			ODINRoot:     app.RuntimeRoot,
			SessionID:    session.ID,
			ProfilePath:  session.ProfilePath,
			Plaintext:    plaintext,
			ArtifactPath: artifactPath,
			KeyProvider:  browserprofilekeys.LoadFromEnv,
		})
		if err != nil {
			return err
		}
		view := newBrowserSessionProfileArtifactView(artifact)
		if command.JSON {
			return commands.WriteJSON(stdout, browserSessionProfileArtifactEnvelope{Artifact: view})
		}
		_, err = fmt.Fprintf(stdout, "browser_session_profile_artifact=%d session=%d status=%s path=%s key_ref=%s\n", view.ID, view.SessionID, view.Status, view.ArtifactPath, view.EncryptionKeyRef)
		return err
	case "create-directory":
		session, err := app.Store.GetBrowserSession(ctx, command.SessionID)
		if err != nil {
			return err
		}
		artifactPath, err := browserSessionFixtureArtifactPath(command.ArtifactName)
		if err != nil {
			return err
		}
		archive, err := browserprofilearchive.Pack(command.SourceDir)
		if err != nil {
			return err
		}
		artifact, err := browserprofileartifacts.Write(ctx, browserprofileartifacts.Params{
			Store:        app.Store,
			ODINRoot:     app.RuntimeRoot,
			SessionID:    session.ID,
			ProfilePath:  session.ProfilePath,
			Plaintext:    archive,
			ArtifactPath: artifactPath,
			KeyProvider:  browserprofilekeys.LoadFromEnv,
		})
		if err != nil {
			return err
		}
		view := newBrowserSessionProfileArtifactView(artifact)
		if command.JSON {
			return commands.WriteJSON(stdout, browserSessionProfileArtifactEnvelope{Artifact: view})
		}
		_, err = fmt.Fprintf(stdout, "browser_session_profile_artifact=%d session=%d status=%s path=%s key_ref=%s\n", view.ID, view.SessionID, view.Status, view.ArtifactPath, view.EncryptionKeyRef)
		return err
	case "list":
		artifacts, err := app.Store.ListBrowserEncryptedProfileArtifacts(ctx, sqlite.ListBrowserEncryptedProfileArtifactsParams{SessionID: command.SessionID})
		if err != nil {
			return err
		}
		views := make([]browserSessionProfileArtifactView, 0, len(artifacts))
		for _, artifact := range artifacts {
			views = append(views, newBrowserSessionProfileArtifactView(artifact))
		}
		if command.JSON {
			return commands.WriteJSON(stdout, browserSessionProfileArtifactListView{Artifacts: views})
		}
		if len(views) == 0 {
			_, err := fmt.Fprintln(stdout, "no browser session profile artifacts")
			return err
		}
		for _, view := range views {
			if _, err := fmt.Fprintf(stdout, "browser_session_profile_artifact=%d session=%d status=%s path=%s key_ref=%s\n", view.ID, view.SessionID, view.Status, view.ArtifactPath, view.EncryptionKeyRef); err != nil {
				return err
			}
		}
		return nil
	case "show":
		artifact, err := app.Store.GetBrowserEncryptedProfileArtifact(ctx, command.ID)
		if err != nil {
			return err
		}
		view := newBrowserSessionProfileArtifactView(artifact)
		if command.JSON {
			return commands.WriteJSON(stdout, browserSessionProfileArtifactEnvelope{Artifact: view})
		}
		_, err = fmt.Fprintf(stdout, "browser_session_profile_artifact=%d session=%d status=%s path=%s key_ref=%s\n", view.ID, view.SessionID, view.Status, view.ArtifactPath, view.EncryptionKeyRef)
		return err
	case "revoke":
		artifact, err := app.Store.MarkBrowserEncryptedProfileArtifactRevoked(ctx, sqlite.MarkBrowserEncryptedProfileArtifactRevokedParams{
			ID:     command.ID,
			Actor:  "operator",
			Reason: "operator revoked encrypted profile artifact metadata",
		})
		if err != nil {
			return err
		}
		view := newBrowserSessionProfileArtifactView(artifact)
		if command.JSON {
			return commands.WriteJSON(stdout, browserSessionProfileArtifactEnvelope{Artifact: view})
		}
		_, err = fmt.Fprintf(stdout, "browser_session_profile_artifact=%d session=%d status=%s path=%s key_ref=%s\n", view.ID, view.SessionID, view.Status, view.ArtifactPath, view.EncryptionKeyRef)
		return err
	case "materialize":
		artifact, err := app.Store.GetBrowserEncryptedProfileArtifact(ctx, command.ID)
		if err != nil {
			return err
		}
		result, err := browserprofilematerialize.Materialize(ctx, browserprofilematerialize.Params{
			Store:       app.Store,
			ODINRoot:    app.RuntimeRoot,
			Artifact:    artifact,
			TargetDir:   command.TargetDir,
			KeyProvider: browserprofilekeys.LoadFromEnv,
			Actor:       "operator",
			Reason:      "operator materialized encrypted profile artifact read-only",
		})
		if err != nil {
			return err
		}
		view := newBrowserSessionProfileMaterializationView(result)
		if command.JSON {
			return commands.WriteJSON(stdout, browserSessionProfileMaterializationEnvelope{Materialization: view})
		}
		_, err = fmt.Fprintf(stdout, "browser_session_profile_materialization artifact=%d session=%d path=%s file=%s read_only=%t\n", view.ArtifactID, view.SessionID, view.MaterializationPath, view.MaterializedFilePath, view.ReadOnly)
		return err
	case "materialize-directory":
		artifact, err := app.Store.GetBrowserEncryptedProfileArtifact(ctx, command.ID)
		if err != nil {
			return err
		}
		result, err := browserprofilematerialize.MaterializeDirectory(ctx, browserprofilematerialize.Params{
			Store:       app.Store,
			ODINRoot:    app.RuntimeRoot,
			Artifact:    artifact,
			TargetDir:   command.TargetDir,
			KeyProvider: browserprofilekeys.LoadFromEnv,
			Actor:       "operator",
			Reason:      "operator materialized encrypted browser profile directory",
		})
		if err != nil {
			return err
		}
		view := newBrowserSessionProfileMaterializationView(result)
		if command.JSON {
			return commands.WriteJSON(stdout, browserSessionProfileMaterializationEnvelope{Materialization: view})
		}
		_, err = fmt.Fprintf(stdout, "browser_session_profile_materialization artifact=%d session=%d path=%s file=%s read_only=%t\n", view.ArtifactID, view.SessionID, view.MaterializationPath, view.MaterializedFilePath, view.ReadOnly)
		return err
	case "cleanup-materialization":
		artifact, err := app.Store.GetBrowserEncryptedProfileArtifact(ctx, command.ID)
		if err != nil {
			return err
		}
		result, err := browserprofilematerialize.Cleanup(ctx, browserprofilematerialize.CleanupParams{
			Store:     app.Store,
			ODINRoot:  app.RuntimeRoot,
			Artifact:  artifact,
			TargetDir: command.TargetDir,
			Actor:     "operator",
			Reason:    "operator cleaned encrypted profile materialization",
		})
		if err != nil {
			return err
		}
		view := newBrowserSessionProfileMaterializationCleanupView(result)
		if command.JSON {
			return commands.WriteJSON(stdout, browserSessionProfileMaterializationEnvelope{Materialization: view})
		}
		_, err = fmt.Fprintf(stdout, "browser_session_profile_materialization artifact=%d session=%d path=%s removed=%t\n", view.ArtifactID, view.SessionID, view.MaterializationPath, view.Removed)
		return err
	default:
		return fmt.Errorf(commands.BrowserUsage)
	}
}

func runBrowserSessionRunner(ctx context.Context, app bootstrap.App, command commands.BrowserCommand, stdout io.Writer) error {
	switch command.RunnerAction {
	case "create":
		request, err := app.Store.GetBrowserSessionLoginRequest(ctx, command.LoginRequestID)
		if err != nil {
			return err
		}
		runner, err := app.Store.CreateBrowserHandoffRunner(ctx, sqlite.CreateBrowserHandoffRunnerParams{
			SessionID:      request.SessionID,
			LoginRequestID: request.ID,
			HandoffID:      request.HandoffID,
			ExpiresAt:      request.ExpiresAt,
		})
		if err != nil {
			return err
		}
		view := newBrowserSessionRunnerView(runner)
		if command.JSON {
			return commands.WriteJSON(stdout, browserSessionRunnerEnvelope{Runner: view})
		}
		_, err = fmt.Fprintf(stdout, "browser_session_runner=%d login_request=%d session=%d status=%s\n", view.ID, view.LoginRequestID, view.SessionID, view.Status)
		return err
	case "list":
		runners, err := app.Store.ListBrowserHandoffRunners(ctx, sqlite.ListBrowserHandoffRunnersParams{LoginRequestID: command.LoginRequestID})
		if err != nil {
			return err
		}
		views := make([]browserSessionRunnerView, 0, len(runners))
		for _, runner := range runners {
			views = append(views, newBrowserSessionRunnerView(runner))
		}
		if command.JSON {
			return commands.WriteJSON(stdout, browserSessionRunnerListView{Runners: views})
		}
		if len(views) == 0 {
			_, err := fmt.Fprintln(stdout, "no browser session handoff runners")
			return err
		}
		for _, view := range views {
			if _, err := fmt.Fprintf(stdout, "browser_session_runner=%d login_request=%d session=%d status=%s\n", view.ID, view.LoginRequestID, view.SessionID, view.Status); err != nil {
				return err
			}
		}
		return nil
	case "show":
		runner, err := app.Store.GetBrowserHandoffRunner(ctx, command.ID)
		if err != nil {
			return err
		}
		view := newBrowserSessionRunnerView(runner)
		if command.JSON {
			return commands.WriteJSON(stdout, browserSessionRunnerEnvelope{Runner: view})
		}
		_, err = fmt.Fprintf(stdout, "browser_session_runner=%d login_request=%d session=%d status=%s\n", view.ID, view.LoginRequestID, view.SessionID, view.Status)
		return err
	case "start":
		runner, err := startBrowserSessionRunner(ctx, app, command.ID)
		if err != nil {
			return err
		}
		view := newBrowserSessionRunnerView(runner)
		if command.JSON {
			return commands.WriteJSON(stdout, browserSessionRunnerEnvelope{Runner: view})
		}
		_, err = fmt.Fprintf(stdout, "browser_session_runner=%d login_request=%d session=%d status=%s\n", view.ID, view.LoginRequestID, view.SessionID, view.Status)
		return err
	case "plan-novnc":
		plan, err := planBrowserSessionRunnerNoVNC(ctx, app, command)
		if err != nil {
			return err
		}
		if command.JSON {
			return commands.WriteJSON(stdout, browserSessionRunnerPlanEnvelope{Plan: plan})
		}
		_, err = fmt.Fprintf(stdout, "browser_session_runner_plan=%d login_request=%d session=%d viewer_url=%s\n", plan.ID, plan.LoginRequestID, plan.SessionID, plan.ViewerURL)
		return err
	case "status":
		runner, err := app.Store.UpdateBrowserHandoffRunnerStatus(ctx, sqlite.UpdateBrowserHandoffRunnerStatusParams{
			ID:     command.ID,
			Status: sqlite.BrowserHandoffRunnerStatus(command.Status),
			Actor:  "operator",
			Reason: "operator updated browser handoff runner metadata",
		})
		if err != nil {
			return err
		}
		view := newBrowserSessionRunnerView(runner)
		if command.JSON {
			return commands.WriteJSON(stdout, browserSessionRunnerEnvelope{Runner: view})
		}
		_, err = fmt.Fprintf(stdout, "browser_session_runner=%d login_request=%d session=%d status=%s\n", view.ID, view.LoginRequestID, view.SessionID, view.Status)
		return err
	case "cancel":
		runner, err := app.Store.CancelBrowserHandoffRunner(ctx, sqlite.CancelBrowserHandoffRunnerParams{
			ID:     command.ID,
			Actor:  "operator",
			Reason: "operator cancelled browser handoff runner metadata",
		})
		if err != nil {
			return err
		}
		view := newBrowserSessionRunnerView(runner)
		if command.JSON {
			return commands.WriteJSON(stdout, browserSessionRunnerEnvelope{Runner: view})
		}
		_, err = fmt.Fprintf(stdout, "browser_session_runner=%d login_request=%d session=%d status=%s\n", view.ID, view.LoginRequestID, view.SessionID, view.Status)
		return err
	default:
		return fmt.Errorf(commands.BrowserUsage)
	}
}

func planBrowserSessionRunnerNoVNC(ctx context.Context, app bootstrap.App, command commands.BrowserCommand) (browserSessionRunnerPlanView, error) {
	runner, err := app.Store.GetBrowserHandoffRunner(ctx, command.ID)
	if err != nil {
		return browserSessionRunnerPlanView{}, err
	}
	if runner.Status != sqlite.BrowserHandoffRunnerStatusRequested {
		return browserSessionRunnerPlanView{}, fmt.Errorf("browser handoff runner status %q cannot plan NoVNC start", runner.Status)
	}
	handoff, err := app.Store.GetBrowserSessionLoginHandoff(ctx, runner.HandoffID)
	if err != nil {
		return browserSessionRunnerPlanView{}, err
	}
	if handoff.LoginRequest.ID != runner.LoginRequestID || handoff.Session.ID != runner.SessionID {
		return browserSessionRunnerPlanView{}, fmt.Errorf("browser handoff runner link mismatch")
	}
	plan, err := browserhandoff.PlanNoVNCStart(browserhandoff.StartRequest{
		SessionID:      handoff.Session.ID,
		LoginRequestID: handoff.LoginRequest.ID,
		HandoffID:      handoff.HandoffID,
		ProfilePath:    handoff.Session.ProfilePath,
		AllowedDomain:  handoff.Session.Domain,
		TimeoutSeconds: browserSessionRunnerTimeoutSeconds(handoff.LoginRequest.ExpiresAt),
	}, browserhandoff.NoVNCRunnerConfig{
		BrowserCommand:         command.NoVNCBrowserCommand,
		BrowserAllowedCommands: command.NoVNCBrowserAllowedCommands,
		DisplayCommand:         command.NoVNCDisplayCommand,
		DisplayAllowedCommands: command.NoVNCDisplayAllowedCommands,
		NoVNCCommand:           command.NoVNCCommand,
		NoVNCAllowedCommands:   command.NoVNCAllowedCommands,
		BindAddr:               command.NoVNCBindAddr,
		PrivateBaseURL:         command.NoVNCPrivateBaseURL,
		TimeoutSeconds:         command.NoVNCTimeoutSeconds,
	})
	if err != nil {
		return browserSessionRunnerPlanView{}, err
	}
	return browserSessionRunnerPlanView{
		ID:             runner.ID,
		SessionID:      runner.SessionID,
		LoginRequestID: runner.LoginRequestID,
		HandoffID:      runner.HandoffID,
		Commands:       plan.Commands,
		BindAddr:       plan.BindAddr,
		PrivateBaseURL: plan.PrivateBaseURL,
		ViewerURL:      plan.ViewerURL,
		TimeoutSeconds: plan.TimeoutSeconds,
	}, nil
}

func startBrowserSessionRunner(ctx context.Context, app bootstrap.App, runnerID int64) (sqlite.BrowserHandoffRunner, error) {
	runner, err := app.Store.GetBrowserHandoffRunner(ctx, runnerID)
	if err != nil {
		return sqlite.BrowserHandoffRunner{}, err
	}
	if runner.Status != sqlite.BrowserHandoffRunnerStatusRequested {
		return sqlite.BrowserHandoffRunner{}, fmt.Errorf("browser handoff runner status %q cannot start", runner.Status)
	}
	handoff, err := app.Store.GetBrowserSessionLoginHandoff(ctx, runner.HandoffID)
	if err != nil {
		return sqlite.BrowserHandoffRunner{}, err
	}
	if handoff.LoginRequest.ID != runner.LoginRequestID || handoff.Session.ID != runner.SessionID {
		return sqlite.BrowserHandoffRunner{}, fmt.Errorf("browser handoff runner link mismatch")
	}
	selectedRunner, err := browserhandoff.RunnerFromEnv()
	if err != nil {
		return sqlite.BrowserHandoffRunner{}, err
	}
	if fixtureRunner, ok := selectedRunner.(browserhandoff.FixtureRunner); ok {
		return startBrowserSessionRunnerWithSupervisor(ctx, app, runner, handoff, fixtureRunner)
	}
	managedProfile, err := materializeBrowserSessionRunnerManagedProfile(ctx, app, runner.ID, handoff.Session, selectedRunner)
	if err != nil {
		return sqlite.BrowserHandoffRunner{}, err
	}
	response, err := selectedRunner.Start(ctx, browserhandoff.StartRequest{
		SessionID:         handoff.Session.ID,
		LoginRequestID:    handoff.LoginRequest.ID,
		HandoffID:         handoff.HandoffID,
		ProfilePath:       handoff.Session.ProfilePath,
		BrowserProfileDir: managedProfile.AbsolutePath,
		AllowedDomain:     handoff.Session.Domain,
		TimeoutSeconds:    browserSessionRunnerTimeoutSeconds(handoff.LoginRequest.ExpiresAt),
		BindAddr:          browserSessionStringPtrValue(runner.BindAddr),
		PrivateBaseURL:    browserSessionStringPtrValue(runner.PrivateBaseURL),
		PublicBaseURL:     browserSessionStringPtrValue(runner.PublicBaseURL),
	})
	if err != nil {
		cleanupBrowserSessionRunnerManagedProfile(ctx, app, managedProfile, "browser handoff runner start failed")
		return sqlite.BrowserHandoffRunner{}, err
	}
	switch response.Status {
	case browserhandoff.StatusStarted:
		return updateBrowserSessionRunnerStartedFromResponse(ctx, app, runner, response, "browser handoff runner started")
	case browserhandoff.StatusCompleted:
		if err := promoteBrowserSessionRunnerManagedProfile(ctx, app, managedProfile, runner.ID); err != nil {
			cleanupBrowserSessionRunnerManagedProfile(ctx, app, managedProfile, "browser handoff runner profile promotion failed")
			return sqlite.BrowserHandoffRunner{}, err
		}
		cleanupBrowserSessionRunnerManagedProfile(ctx, app, managedProfile, "browser handoff runner completed")
		started, err := updateBrowserSessionRunnerStartedFromResponse(ctx, app, runner, response, "browser handoff runner started")
		if err != nil {
			return sqlite.BrowserHandoffRunner{}, err
		}
		return app.Store.UpdateBrowserHandoffRunnerStatus(ctx, sqlite.UpdateBrowserHandoffRunnerStatusParams{
			ID:     started.ID,
			Status: sqlite.BrowserHandoffRunnerStatusCompleted,
			Actor:  "operator",
			Reason: "browser handoff runner completed",
		})
	case browserhandoff.StatusNotImplemented:
		cleanupBrowserSessionRunnerManagedProfile(ctx, app, managedProfile, "browser handoff runner not implemented")
		errorCode := response.ErrorCode
		if strings.TrimSpace(errorCode) == "" {
			errorCode = "not_implemented"
		}
		errorMessage := response.ErrorMessage
		if strings.TrimSpace(errorMessage) == "" {
			errorMessage = "browser handoff runner process boundary is not implemented"
		}
		return app.Store.UpdateBrowserHandoffRunnerStatus(ctx, sqlite.UpdateBrowserHandoffRunnerStatusParams{
			ID:           runner.ID,
			Status:       sqlite.BrowserHandoffRunnerStatusFailed,
			ErrorCode:    &errorCode,
			ErrorMessage: &errorMessage,
			Actor:        "operator",
			Reason:       "browser handoff StubRunner returned not_implemented",
		})
	case browserhandoff.StatusFailed:
		cleanupBrowserSessionRunnerManagedProfile(ctx, app, managedProfile, "browser handoff runner failed")
		targetRunner := runner
		if browserSessionRunnerResponseHasStartMetadata(response) {
			started, err := updateBrowserSessionRunnerStartedFromResponse(ctx, app, runner, response, "browser handoff runner started before failure")
			if err != nil {
				return sqlite.BrowserHandoffRunner{}, err
			}
			targetRunner = started
		}
		errorCode := response.ErrorCode
		if strings.TrimSpace(errorCode) == "" {
			errorCode = "fixture_failed"
		}
		errorMessage := response.ErrorMessage
		if strings.TrimSpace(errorMessage) == "" {
			errorMessage = "browser handoff fixture runner failed"
		}
		return app.Store.UpdateBrowserHandoffRunnerStatus(ctx, sqlite.UpdateBrowserHandoffRunnerStatusParams{
			ID:             targetRunner.ID,
			Status:         sqlite.BrowserHandoffRunnerStatusFailed,
			RunnerID:       nonEmptyBrowserSessionStringPtr(response.RunnerID),
			ProcessID:      positiveBrowserSessionInt64Ptr(response.ProcessID),
			ErrorCode:      &errorCode,
			ErrorMessage:   &errorMessage,
			Actor:          "operator",
			Reason:         "browser handoff fixture runner failed",
			ChildProcesses: browserSessionRunnerProcessEvidence(response.ChildProcesses),
		})
	case browserhandoff.StatusExpired:
		cleanupBrowserSessionRunnerManagedProfile(ctx, app, managedProfile, "browser handoff runner expired")
		targetRunner := runner
		if browserSessionRunnerResponseHasStartMetadata(response) {
			started, err := updateBrowserSessionRunnerStartedFromResponse(ctx, app, runner, response, "browser handoff runner started before timeout")
			if err != nil {
				return sqlite.BrowserHandoffRunner{}, err
			}
			targetRunner = started
		}
		errorCode := response.ErrorCode
		if strings.TrimSpace(errorCode) == "" {
			errorCode = "fixture_timeout"
		}
		errorMessage := response.ErrorMessage
		if strings.TrimSpace(errorMessage) == "" {
			errorMessage = "browser handoff fixture runner timed out"
		}
		return app.Store.UpdateBrowserHandoffRunnerStatus(ctx, sqlite.UpdateBrowserHandoffRunnerStatusParams{
			ID:             targetRunner.ID,
			Status:         sqlite.BrowserHandoffRunnerStatusExpired,
			RunnerID:       nonEmptyBrowserSessionStringPtr(response.RunnerID),
			ProcessID:      positiveBrowserSessionInt64Ptr(response.ProcessID),
			ErrorCode:      &errorCode,
			ErrorMessage:   &errorMessage,
			Actor:          "operator",
			Reason:         "browser handoff fixture runner timed out",
			ChildProcesses: browserSessionRunnerProcessEvidence(response.ChildProcesses),
		})
	default:
		return sqlite.BrowserHandoffRunner{}, fmt.Errorf("unsupported browser handoff runner start status %q", response.Status)
	}
}

func startBrowserSessionRunnerWithSupervisor(ctx context.Context, app bootstrap.App, runner sqlite.BrowserHandoffRunner, handoff sqlite.BrowserSessionLoginHandoff, fixtureRunner browserhandoff.FixtureRunner) (sqlite.BrowserHandoffRunner, error) {
	timeoutSeconds := fixtureRunner.TimeoutSeconds
	if timeoutSeconds <= 0 {
		timeoutSeconds = browserSessionRunnerTimeoutSeconds(handoff.LoginRequest.ExpiresAt)
	}
	supervisor := browserhandoff.BoundedProcessSupervisor{Runner: browserhandoff.NewExecCommandRunner()}
	handle, err := supervisor.StartProcess(ctx, browserhandoff.StartProcessRequest{
		Role:            "fixture",
		CommandPath:     fixtureRunner.Command,
		Args:            fixtureRunner.Args,
		TimeoutSeconds:  timeoutSeconds,
		AllowedCommands: fixtureRunner.AllowedCommands,
	})
	if err != nil {
		return sqlite.BrowserHandoffRunner{}, err
	}
	runnerID := fmt.Sprintf("fixture-%d", handle.PID)
	processID := handle.PID
	started, err := app.Store.UpdateBrowserHandoffRunnerStatus(ctx, sqlite.UpdateBrowserHandoffRunnerStatusParams{
		ID:        runner.ID,
		Status:    sqlite.BrowserHandoffRunnerStatusStarted,
		RunnerID:  &runnerID,
		ProcessID: &processID,
		Actor:     "operator",
		Reason:    "browser handoff fixture supervisor started",
	})
	if err != nil {
		_, _ = supervisor.CancelProcess(ctx, handle, "failed to persist runner start")
		return sqlite.BrowserHandoffRunner{}, err
	}
	result, err := supervisor.WaitProcess(ctx, handle)
	if err != nil {
		return sqlite.BrowserHandoffRunner{}, err
	}
	switch result.Status {
	case browserhandoff.ProcessStatusExited:
		return app.Store.UpdateBrowserHandoffRunnerStatus(ctx, sqlite.UpdateBrowserHandoffRunnerStatusParams{
			ID:     started.ID,
			Status: sqlite.BrowserHandoffRunnerStatusCompleted,
			Actor:  "operator",
			Reason: "browser handoff fixture supervisor completed",
		})
	case browserhandoff.ProcessStatusTimeout:
		errorCode := "fixture_timeout"
		errorMessage := browserSessionRunnerProcessErrorMessage(result, "browser handoff fixture runner timed out")
		return app.Store.UpdateBrowserHandoffRunnerStatus(ctx, sqlite.UpdateBrowserHandoffRunnerStatusParams{
			ID:           started.ID,
			Status:       sqlite.BrowserHandoffRunnerStatusExpired,
			ErrorCode:    &errorCode,
			ErrorMessage: &errorMessage,
			Actor:        "operator",
			Reason:       "browser handoff fixture supervisor timed out",
		})
	case browserhandoff.ProcessStatusCancelled:
		errorCode := "fixture_cancelled"
		errorMessage := browserSessionRunnerProcessErrorMessage(result, "browser handoff fixture runner cancelled")
		return app.Store.UpdateBrowserHandoffRunnerStatus(ctx, sqlite.UpdateBrowserHandoffRunnerStatusParams{
			ID:           started.ID,
			Status:       sqlite.BrowserHandoffRunnerStatusCancelled,
			ErrorCode:    &errorCode,
			ErrorMessage: &errorMessage,
			Actor:        "operator",
			Reason:       "browser handoff fixture supervisor cancelled",
		})
	case browserhandoff.ProcessStatusFailed:
		errorCode := "fixture_failed"
		errorMessage := browserSessionRunnerProcessErrorMessage(result, "browser handoff fixture runner failed")
		return app.Store.UpdateBrowserHandoffRunnerStatus(ctx, sqlite.UpdateBrowserHandoffRunnerStatusParams{
			ID:           started.ID,
			Status:       sqlite.BrowserHandoffRunnerStatusFailed,
			ErrorCode:    &errorCode,
			ErrorMessage: &errorMessage,
			Actor:        "operator",
			Reason:       "browser handoff fixture supervisor failed",
		})
	default:
		return sqlite.BrowserHandoffRunner{}, fmt.Errorf("unsupported browser handoff process status %q", result.Status)
	}
}

func updateBrowserSessionRunnerStartedFromResponse(ctx context.Context, app bootstrap.App, runner sqlite.BrowserHandoffRunner, response browserhandoff.StartResponse, reason string) (sqlite.BrowserHandoffRunner, error) {
	return app.Store.UpdateBrowserHandoffRunnerStatus(ctx, sqlite.UpdateBrowserHandoffRunnerStatusParams{
		ID:             runner.ID,
		Status:         sqlite.BrowserHandoffRunnerStatusStarted,
		ViewerURL:      nonEmptyBrowserSessionStringPtr(response.ViewerURL),
		RunnerID:       nonEmptyBrowserSessionStringPtr(response.RunnerID),
		ProcessID:      positiveBrowserSessionInt64Ptr(response.ProcessID),
		BindAddr:       nonEmptyBrowserSessionStringPtr(response.BindAddr),
		PrivateBaseURL: nonEmptyBrowserSessionStringPtr(response.PrivateBaseURL),
		Actor:          "operator",
		Reason:         reason,
	})
}

type browserSessionRunnerManagedProfile struct {
	Artifact     sqlite.BrowserEncryptedProfileArtifact
	TargetDir    string
	RelativePath string
	AbsolutePath string
}

func materializeBrowserSessionRunnerManagedProfile(ctx context.Context, app bootstrap.App, runnerID int64, session sqlite.BrowserSession, selectedRunner browserhandoff.Runner) (browserSessionRunnerManagedProfile, error) {
	if _, ok := selectedRunner.(browserhandoff.NoVNCRunner); !ok {
		return browserSessionRunnerManagedProfile{}, nil
	}
	if session.ProfileStoragePolicy != sqlite.BrowserSessionProfileStoragePolicyEncryptedRequired {
		return browserSessionRunnerManagedProfile{}, nil
	}
	artifacts, err := app.Store.ListBrowserEncryptedProfileArtifacts(ctx, sqlite.ListBrowserEncryptedProfileArtifactsParams{
		SessionID: session.ID,
		Status:    sqlite.BrowserEncryptedProfileArtifactStatusEncrypted,
	})
	if err != nil {
		return browserSessionRunnerManagedProfile{}, err
	}
	if len(artifacts) == 0 {
		return browserSessionRunnerManagedProfile{}, nil
	}
	artifact := artifacts[len(artifacts)-1]
	targetDir := fmt.Sprintf("runtime/browser-profile-materializations/runner-%d-artifact-%d", runnerID, artifact.ID)
	result, err := browserprofilematerialize.MaterializeDirectory(ctx, browserprofilematerialize.Params{
		Store:       app.Store,
		ODINRoot:    app.RuntimeRoot,
		Artifact:    artifact,
		TargetDir:   targetDir,
		KeyProvider: browserprofilekeys.LoadFromEnv,
		Actor:       "operator",
		Reason:      "browser handoff runner materialized encrypted browser profile directory",
	})
	if err != nil {
		return browserSessionRunnerManagedProfile{}, err
	}
	return browserSessionRunnerManagedProfile{
		Artifact:     artifact,
		TargetDir:    targetDir,
		RelativePath: result.MaterializationPath,
		AbsolutePath: filepath.Join(app.RuntimeRoot, filepath.FromSlash(result.MaterializationPath)),
	}, nil
}

func promoteBrowserSessionRunnerManagedProfile(ctx context.Context, app bootstrap.App, profile browserSessionRunnerManagedProfile, runnerID int64) error {
	if profile.Artifact.ID <= 0 || strings.TrimSpace(profile.AbsolutePath) == "" {
		return nil
	}
	archive, err := browserprofilearchive.Pack(profile.AbsolutePath)
	if err != nil {
		return err
	}
	artifactPath, err := browserSessionFixtureArtifactPath(fmt.Sprintf("runner-%d-profile-%d", runnerID, time.Now().UTC().UnixNano()))
	if err != nil {
		return err
	}
	_, err = browserprofileartifacts.Write(ctx, browserprofileartifacts.Params{
		Store:        app.Store,
		ODINRoot:     app.RuntimeRoot,
		SessionID:    profile.Artifact.SessionID,
		ProfilePath:  profile.Artifact.ProfilePath,
		Plaintext:    archive,
		ArtifactPath: artifactPath,
		KeyProvider:  browserprofilekeys.LoadFromEnv,
	})
	return err
}

func cleanupBrowserSessionRunnerManagedProfile(ctx context.Context, app bootstrap.App, profile browserSessionRunnerManagedProfile, reason string) {
	if profile.Artifact.ID <= 0 || strings.TrimSpace(profile.TargetDir) == "" {
		return
	}
	_, _ = browserprofilematerialize.Cleanup(ctx, browserprofilematerialize.CleanupParams{
		Store:     app.Store,
		ODINRoot:  app.RuntimeRoot,
		Artifact:  profile.Artifact,
		TargetDir: profile.TargetDir,
		Actor:     "operator",
		Reason:    reason,
	})
}

func browserSessionRunnerResponseHasStartMetadata(response browserhandoff.StartResponse) bool {
	return strings.TrimSpace(response.RunnerID) != "" ||
		response.ProcessID > 0 ||
		strings.TrimSpace(response.ViewerURL) != ""
}

func browserSessionRunnerProcessErrorMessage(result browserhandoff.ProcessResult, fallback string) string {
	for _, candidate := range []string{result.ErrorMessage, result.Stderr, result.Stdout} {
		if trimmed := strings.TrimSpace(candidate); trimmed != "" {
			return trimmed
		}
	}
	return fallback
}

func browserSessionRunnerProcessEvidence(results []browserhandoff.ProcessResult) []runtimeevents.BrowserHandoffRunnerProcessEvidence {
	if len(results) == 0 {
		return nil
	}
	evidence := make([]runtimeevents.BrowserHandoffRunnerProcessEvidence, 0, len(results))
	for _, result := range results {
		evidence = append(evidence, runtimeevents.BrowserHandoffRunnerProcessEvidence{
			PID:           result.PID,
			Role:          strings.TrimSpace(result.Role),
			CommandPath:   strings.TrimSpace(result.CommandPath),
			Status:        string(result.Status),
			StartedAt:     formatBrowserSessionProcessTime(result.StartedAt),
			ExitedAt:      formatBrowserSessionProcessTimePtr(result.ExitedAt),
			StdoutExcerpt: browserSessionRunnerEvidenceExcerpt(result.Stdout),
			StderrExcerpt: browserSessionRunnerEvidenceExcerpt(result.Stderr),
			ErrorMessage:  browserSessionRunnerEvidenceExcerpt(result.ErrorMessage),
		})
	}
	return evidence
}

func formatBrowserSessionProcessTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339Nano)
}

func formatBrowserSessionProcessTimePtr(value *time.Time) string {
	if value == nil {
		return ""
	}
	return formatBrowserSessionProcessTime(*value)
}

func browserSessionRunnerEvidenceExcerpt(value string) string {
	value = strings.TrimSpace(value)
	if len(value) <= 512 {
		return value
	}
	return value[:512]
}

func browserSessionRunnerTimeoutSeconds(expiresAt time.Time) int {
	remaining := time.Until(expiresAt)
	if remaining <= 0 {
		return 0
	}
	seconds := int(remaining.Seconds())
	if seconds <= 0 {
		return 1
	}
	return seconds
}

func prepareBrowserSessionProfile(ctx context.Context, app bootstrap.App, session sqlite.BrowserSession) (browserSessionProfileView, error) {
	if session.Status == sqlite.BrowserSessionStatusRevoked {
		return browserSessionProfileView{}, fmt.Errorf("revoked browser session cannot prepare profile")
	}
	profilePath, absPath, err := resolveBrowserSessionProfilePath(app.RuntimeRoot, session.ProfilePath)
	if err != nil {
		return browserSessionProfileView{}, err
	}
	created := false
	info, err := os.Stat(absPath)
	switch {
	case err == nil:
		if !info.IsDir() {
			return browserSessionProfileView{}, fmt.Errorf("browser session profile path exists and is not a directory")
		}
	case os.IsNotExist(err):
		if err := os.MkdirAll(absPath, 0o700); err != nil {
			return browserSessionProfileView{}, err
		}
		created = true
	default:
		return browserSessionProfileView{}, err
	}
	if err := os.Chmod(absPath, 0o700); err != nil {
		return browserSessionProfileView{}, err
	}
	if err := app.Store.RecordBrowserSessionProfilePrepared(ctx, sqlite.RecordBrowserSessionProfilePreparedParams{
		SessionID:   session.ID,
		ProfilePath: profilePath,
		Created:     created,
		Actor:       "operator",
	}); err != nil {
		return browserSessionProfileView{}, err
	}
	return browserSessionProfileView{
		SessionID:         session.ID,
		ProfilePath:       profilePath,
		ProfilePathExists: browserSessionProfilePathExists(app.RuntimeRoot, profilePath),
		Created:           created,
	}, nil
}

func resolveBrowserSessionProfilePath(runtimeRoot string, profilePath string) (string, string, error) {
	profilePath, err := sqlite.ValidateBrowserSessionProfilePath(profilePath)
	if err != nil {
		return "", "", err
	}
	absRuntimeRoot, err := filepath.Abs(runtimeRoot)
	if err != nil {
		return "", "", err
	}
	absPath := filepath.Join(absRuntimeRoot, filepath.FromSlash(profilePath))
	rel, err := filepath.Rel(absRuntimeRoot, absPath)
	if err != nil {
		return "", "", err
	}
	if rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." || filepath.IsAbs(rel) {
		return "", "", fmt.Errorf("browser session profile path must stay under ODIN_ROOT")
	}
	return profilePath, absPath, nil
}

func browserSessionPermissionTier(value string) sqlite.BrowserSessionPermissionTier {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "authenticated_read":
		return sqlite.BrowserSessionPermissionTierAuthenticatedReadOnly
	default:
		return sqlite.BrowserSessionPermissionTier(strings.ToLower(strings.TrimSpace(value)))
	}
}

func newBrowserSessionView(runtimeRoot string, session sqlite.BrowserSession) browserSessionView {
	return browserSessionView{
		ID:                   session.ID,
		Name:                 session.Name,
		Domain:               session.Domain,
		AccountHint:          session.AccountHint,
		PermissionTier:       string(session.PermissionTier),
		Status:               string(session.Status),
		ProfileStoragePolicy: string(session.ProfileStoragePolicy),
		ProfilePath:          session.ProfilePath,
		ProfilePathExists:    browserSessionProfilePathExists(runtimeRoot, session.ProfilePath),
		CreatedAt:            formatBrowserSessionTime(session.CreatedAt),
		UpdatedAt:            formatBrowserSessionTime(session.UpdatedAt),
		LastVerifiedAt:       formatBrowserSessionOptionalTime(session.LastVerifiedAt),
		ExpiresAt:            formatBrowserSessionOptionalTime(session.ExpiresAt),
		RevokedAt:            formatBrowserSessionOptionalTime(session.RevokedAt),
	}
}

func browserSessionProfilePathExists(runtimeRoot string, profilePath string) bool {
	profilePath = strings.TrimSpace(profilePath)
	if profilePath == "" || filepath.IsAbs(profilePath) {
		return false
	}
	_, err := os.Stat(filepath.Join(runtimeRoot, filepath.FromSlash(profilePath)))
	return err == nil
}

func newBrowserSessionProfileArtifactView(artifact sqlite.BrowserEncryptedProfileArtifact) browserSessionProfileArtifactView {
	return browserSessionProfileArtifactView{
		ID:               artifact.ID,
		SessionID:        artifact.SessionID,
		Status:           string(artifact.Status),
		ProfilePath:      artifact.ProfilePath,
		ArtifactPath:     artifact.EncryptedArtifactPath,
		EncryptionKeyRef: artifact.EncryptionKeyRef,
		CreatedAt:        formatBrowserSessionTime(artifact.CreatedAt),
		UpdatedAt:        formatBrowserSessionTime(artifact.UpdatedAt),
		ExpiresAt:        formatBrowserSessionOptionalTime(artifact.ExpiresAt),
		RevokedAt:        formatBrowserSessionOptionalTime(artifact.RevokedAt),
		CleanedAt:        formatBrowserSessionOptionalTime(artifact.CleanedAt),
		ErrorCode:        browserSessionStringPtrValue(artifact.ErrorCode),
		ErrorMessage:     browserSessionStringPtrValue(artifact.ErrorMessage),
	}
}

func newBrowserSessionProfileMaterializationView(result browserprofilematerialize.Result) browserSessionProfileMaterializationView {
	return browserSessionProfileMaterializationView{
		ArtifactID:           result.ArtifactID,
		SessionID:            result.SessionID,
		ArtifactPath:         result.ArtifactPath,
		MaterializationPath:  result.MaterializationPath,
		MaterializedFilePath: result.MaterializedFilePath,
		ReadOnly:             result.ReadOnly,
	}
}

func newBrowserSessionProfileMaterializationCleanupView(result browserprofilematerialize.CleanupResult) browserSessionProfileMaterializationView {
	return browserSessionProfileMaterializationView{
		ArtifactID:          result.ArtifactID,
		SessionID:           result.SessionID,
		ArtifactPath:        result.ArtifactPath,
		MaterializationPath: result.MaterializationPath,
		Removed:             result.Removed,
	}
}

func browserSessionFixtureArtifactPath(name string) (string, error) {
	name = strings.TrimSpace(name)
	if strings.HasSuffix(name, ".enc") {
		name = strings.TrimSuffix(name, ".enc")
	}
	if name == "" || name == "." || name == ".." {
		return "", fmt.Errorf("browser profile fixture artifact name is required")
	}
	if strings.ContainsAny(name, `/\`) {
		return "", fmt.Errorf("browser profile fixture artifact name must be one safe component")
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '-' || r == '_' || r == '.':
		default:
			return "", fmt.Errorf("browser profile fixture artifact name contains unsafe component %q", name)
		}
	}
	if err := rejectBrowserSessionFixtureMetadata(name); err != nil {
		return "", err
	}
	return filepath.ToSlash(filepath.Join("browser-sessions", "encrypted-profiles", name+".enc")), nil
}

func readBrowserSessionFixturePlaintext(runtimeRoot string, plaintextFile string) ([]byte, error) {
	plaintextFile = strings.TrimSpace(plaintextFile)
	if plaintextFile == "" {
		return nil, fmt.Errorf("--plaintext-file is required")
	}
	absPath, err := filepath.Abs(plaintextFile)
	if err != nil {
		return nil, fmt.Errorf("browser profile fixture plaintext path: %w", err)
	}
	if err := rejectBrowserSessionFixtureRuntimePath(runtimeRoot, absPath); err != nil {
		return nil, err
	}
	info, err := os.Stat(absPath)
	if err != nil {
		return nil, fmt.Errorf("read plaintext fixture: %w", err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("read plaintext fixture: path is a directory")
	}
	plaintext, err := os.ReadFile(absPath)
	if err != nil {
		return nil, fmt.Errorf("read plaintext fixture: %w", err)
	}
	return plaintext, nil
}

func rejectBrowserSessionFixtureRuntimePath(runtimeRoot string, absPath string) error {
	rootAbs, err := filepath.Abs(runtimeRoot)
	if err != nil {
		return fmt.Errorf("ODIN_ROOT absolute path: %w", err)
	}
	browserRoot := filepath.Join(filepath.Clean(rootAbs), "browser-sessions")
	rel, err := filepath.Rel(browserRoot, absPath)
	if err != nil {
		return fmt.Errorf("read plaintext fixture path: %w", err)
	}
	if rel == "." || (!strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != ".." && !filepath.IsAbs(rel)) {
		return fmt.Errorf("read plaintext fixture: file must not come from ODIN_ROOT/browser-sessions")
	}
	return nil
}

func rejectBrowserSessionFixtureMetadata(values ...string) error {
	for _, value := range values {
		lower := strings.ToLower(value)
		for _, forbidden := range []string{"password", "passkey", "totp", "backup_code", "cookie", "credential", "profile_bytes"} {
			if strings.Contains(lower, forbidden) {
				return fmt.Errorf("browser profile fixture artifact forbidden metadata marker %q", forbidden)
			}
		}
	}
	return nil
}

func newBrowserSessionLoginRequestView(request sqlite.BrowserSessionLoginRequest) browserSessionLoginRequestView {
	return browserSessionLoginRequestView{
		ID:          request.ID,
		SessionID:   request.SessionID,
		Status:      string(request.Status),
		HandoffID:   request.HandoffID,
		HandoffURL:  cloneBrowserSessionStringPtr(request.HandoffURL),
		ExpiresAt:   formatBrowserSessionTime(request.ExpiresAt),
		CompletedAt: formatBrowserSessionOptionalTime(request.CompletedAt),
		CreatedAt:   formatBrowserSessionTime(request.CreatedAt),
		UpdatedAt:   formatBrowserSessionTime(request.UpdatedAt),
	}
}

func newBrowserSessionHandoffView(handoff sqlite.BrowserSessionLoginHandoff) browserSessionHandoffView {
	return browserSessionHandoffView{
		HandoffID:      handoff.HandoffID,
		LoginRequestID: handoff.LoginRequest.ID,
		SessionID:      handoff.Session.ID,
		SessionName:    handoff.Session.Name,
		Domain:         handoff.Session.Domain,
		AccountHint:    handoff.Session.AccountHint,
		ExpiresAt:      formatBrowserSessionTime(handoff.LoginRequest.ExpiresAt),
		Status:         string(handoff.LoginRequest.Status),
		AllowedActions: "manual_login_only",
	}
}

func newBrowserSessionRunnerView(runner sqlite.BrowserHandoffRunner) browserSessionRunnerView {
	return browserSessionRunnerView{
		ID:                  runner.ID,
		SessionID:           runner.SessionID,
		LoginRequestID:      runner.LoginRequestID,
		HandoffID:           runner.HandoffID,
		Status:              string(runner.Status),
		RealBrowserEvidence: browserSessionRunnerRealBrowserEvidence(runner),
		ViewerURL:           cloneBrowserSessionStringPtr(runner.ViewerURL),
		RunnerID:            cloneBrowserSessionStringPtr(runner.RunnerID),
		ProcessID:           cloneBrowserSessionInt64Ptr(runner.ProcessID),
		BindAddr:            cloneBrowserSessionStringPtr(runner.BindAddr),
		PrivateBaseURL:      cloneBrowserSessionStringPtr(runner.PrivateBaseURL),
		PublicBaseURL:       cloneBrowserSessionStringPtr(runner.PublicBaseURL),
		ExpiresAt:           formatBrowserSessionTime(runner.ExpiresAt),
		StartedAt:           formatBrowserSessionOptionalTime(runner.StartedAt),
		ExitedAt:            formatBrowserSessionOptionalTime(runner.ExitedAt),
		CompletedAt:         formatBrowserSessionOptionalTime(runner.CompletedAt),
		CancelledAt:         formatBrowserSessionOptionalTime(runner.CancelledAt),
		CreatedAt:           formatBrowserSessionTime(runner.CreatedAt),
		UpdatedAt:           formatBrowserSessionTime(runner.UpdatedAt),
		ErrorCode:           cloneBrowserSessionStringPtr(runner.ErrorCode),
		ErrorMessage:        cloneBrowserSessionStringPtr(runner.ErrorMessage),
	}
}

func browserSessionRunnerRealBrowserEvidence(runner sqlite.BrowserHandoffRunner) bool {
	return strings.HasPrefix(browserSessionStringPtrValue(runner.RunnerID), "novnc-real-")
}

func cloneBrowserSessionStringPtr(value *string) *string {
	if value == nil {
		return nil
	}
	ptr := new(string)
	*ptr = *value
	return ptr
}

func browserSessionStringPtrValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func nonEmptyBrowserSessionStringPtr(value string) *string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return &value
}

func cloneBrowserSessionInt64Ptr(value *int64) *int64 {
	if value == nil {
		return nil
	}
	ptr := new(int64)
	*ptr = *value
	return ptr
}

func positiveBrowserSessionInt64Ptr(value int64) *int64 {
	if value <= 0 {
		return nil
	}
	return &value
}

func formatBrowserSessionOptionalTime(value *time.Time) string {
	if value == nil {
		return ""
	}
	return formatBrowserSessionTime(*value)
}

func formatBrowserSessionTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339)
}
