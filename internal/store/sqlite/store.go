package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"os"
	"strings"
	"sync"
	"time"

	runtimeevents "odin-os/internal/runtime/events"

	_ "modernc.org/sqlite"
)

var ErrWorktreeLeaseConflict = errors.New("worktree lease conflict")
var ErrTaskIntakeConflict = errors.New("task intake conflict")
var ErrRuntimeStateBootMismatch = errors.New("runtime state boot mismatch")
var ErrRuntimeStateConcurrentUpdate = errors.New("runtime state concurrent update")
var ErrDelegationMaterializationConflict = errors.New("delegation materialization conflict")

const (
	runtimeStateSingletonKey       = "primary"
	runtimeStateStreamID           = int64(1)
	runtimeStateScope              = "service"
	managedProjectInitiativeKind   = "managed_project"
	managedProjectInitiativeStatus = "active"
	companionKindAssistant         = "assistant"
	companionKindAdvisor           = "advisor"
	companionKindOperator          = "operator"
	companionKindSpecialist        = "specialist"
	defaultCompanionCharter        = "Default companion for this workspace."
	defaultCompanionStatus         = "active"
	defaultCompanionTitlePrimary   = "Primary Assistant"
	defaultCompanionTitleDefault   = "Default Companion"
)

type Store struct {
	db                      *sql.DB
	closeOnce               sync.Once
	Now                     func() time.Time
	BrowserSessionHandoffID func() (string, error)
}

type MaterializeDelegationBatchParams struct {
	ParentTaskID int64
	Delegations  []CreateDelegationParams
}

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path+"?_busy_timeout=5000")
	if err != nil {
		return nil, err
	}

	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	if _, err := db.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		_ = db.Close()
		return nil, err
	}
	if _, err := db.Exec(`PRAGMA busy_timeout = 5000`); err != nil {
		_ = db.Close()
		return nil, err
	}
	if fastTestPragmasEnabled() {
		for _, statement := range []string{
			`PRAGMA journal_mode = MEMORY`,
			`PRAGMA synchronous = OFF`,
			`PRAGMA temp_store = MEMORY`,
		} {
			if _, err := db.Exec(statement); err != nil {
				_ = db.Close()
				return nil, err
			}
		}
	}

	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}

	return &Store{db: db}, nil
}

func fastTestPragmasEnabled() bool {
	return os.Getenv("ODIN_SQLITE_FAST_TEST_PRAGMAS") == "1"
}

func (store *Store) Close() error {
	var err error
	store.closeOnce.Do(func() {
		err = store.db.Close()
	})
	return err
}

func (store *Store) DB() *sql.DB {
	return store.db
}

func (store *Store) now() time.Time {
	if store.Now != nil {
		return store.Now().UTC()
	}
	return time.Now().UTC()
}

func (store *Store) CreateProject(ctx context.Context, params CreateProjectParams) (Project, error) {
	now := store.now()
	var project Project

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			INSERT INTO projects (key, name, scope, git_root, default_branch, github_repo, manifest_path, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			params.Key,
			params.Name,
			params.Scope,
			params.GitRoot,
			params.DefaultBranch,
			nullIfEmpty(params.GitHubRepo),
			params.ManifestPath,
			formatTime(now),
			formatTime(now),
		)
		if err != nil {
			return err
		}

		projectID, err := result.LastInsertId()
		if err != nil {
			return err
		}

		project = Project{
			ID:            projectID,
			Key:           params.Key,
			Name:          params.Name,
			Scope:         params.Scope,
			GitRoot:       params.GitRoot,
			DefaultBranch: params.DefaultBranch,
			GitHubRepo:    params.GitHubRepo,
			ManifestPath:  params.ManifestPath,
			CreatedAt:     now,
			UpdatedAt:     now,
		}

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamProject,
			StreamID:   project.ID,
			EventType:  runtimeevents.EventProjectCreated,
			Scope:      project.Scope,
			ProjectID:  &project.ID,
			Payload: runtimeevents.ProjectCreatedPayload{
				Key:           project.Key,
				Name:          project.Name,
				Scope:         project.Scope,
				GitRoot:       project.GitRoot,
				DefaultBranch: project.DefaultBranch,
				GitHubRepo:    project.GitHubRepo,
				ManifestPath:  project.ManifestPath,
			},
			OccurredAt: now,
		})
	})

	return project, err
}

func (store *Store) UpsertProject(ctx context.Context, params UpsertProjectParams) (Project, error) {
	now := store.now()
	var project Project

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		record, err := store.upsertProjectTx(ctx, tx, params, now)
		if err != nil {
			return err
		}
		project = record
		return nil
	})

	return project, err
}

func (store *Store) UpsertExternalIssue(ctx context.Context, params UpsertExternalIssueParams) (ExternalIssue, error) {
	now := store.now()
	var issue ExternalIssue
	acceptanceCriteriaJSON := EncodeAcceptanceCriteriaJSON(params.AcceptanceCriteria)

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO external_issues (
				project_id,
				provider,
				repo,
				number,
				title,
				body_hash,
				url,
				state,
				labels_json,
				sync_status,
				sync_cursor,
				acceptance_criteria_json,
				last_synced_at,
				created_at,
				updated_at
			)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(provider, repo, number) DO UPDATE SET
				project_id = excluded.project_id,
				title = excluded.title,
				body_hash = excluded.body_hash,
				url = excluded.url,
				state = excluded.state,
				labels_json = excluded.labels_json,
				sync_status = excluded.sync_status,
				sync_cursor = excluded.sync_cursor,
				acceptance_criteria_json = excluded.acceptance_criteria_json,
				last_synced_at = excluded.last_synced_at,
				updated_at = excluded.updated_at
		`,
			params.ProjectID,
			params.Provider,
			params.Repo,
			params.Number,
			params.Title,
			params.BodyHash,
			params.URL,
			params.State,
			params.LabelsJSON,
			params.SyncStatus,
			params.SyncCursor,
			acceptanceCriteriaJSON,
			formatTime(now),
			formatTime(now),
			formatTime(now),
		); err != nil {
			return err
		}

		record, err := scanExternalIssue(tx.QueryRowContext(ctx, `
			SELECT id, project_id, provider, repo, number, title, body_hash, url, state, labels_json, sync_status, sync_cursor, acceptance_criteria_json, last_synced_at, created_at, updated_at
			FROM external_issues
			WHERE provider = ? AND repo = ? AND number = ?
		`, params.Provider, params.Repo, params.Number))
		if err != nil {
			return err
		}
		issue = record
		return nil
	})

	return issue, err
}

func (store *Store) UpsertPullRequestHandoff(ctx context.Context, params UpsertPullRequestHandoffParams) (PullRequestHandoff, error) {
	now := store.now()
	var handoff PullRequestHandoff
	testsJSON := EncodeStringListJSON(params.Tests)
	risksJSON := EncodeStringListJSON(params.Risks)
	blockersJSON := EncodeStringListJSON(params.Blockers)
	selectedRolesJSON := EncodeStringListJSON(params.SelectedRoles)

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO pull_request_handoffs (
				project_id,
				provider,
				repo,
				number,
				url,
				state,
				issue_url,
				branch,
				title,
				summary,
				tests_json,
				risks_json,
				blockers_json,
				selected_roles_json,
				review_state,
				created_at,
				updated_at
			)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(project_id, issue_url, branch, provider, repo, number) DO UPDATE SET
				url = excluded.url,
				state = excluded.state,
				title = excluded.title,
				summary = excluded.summary,
				tests_json = excluded.tests_json,
				risks_json = excluded.risks_json,
				blockers_json = excluded.blockers_json,
				selected_roles_json = excluded.selected_roles_json,
				review_state = excluded.review_state,
				updated_at = excluded.updated_at
		`,
			params.ProjectID,
			params.Provider,
			params.Repo,
			params.Number,
			params.URL,
			params.State,
			params.IssueURL,
			params.Branch,
			params.Title,
			params.Summary,
			testsJSON,
			risksJSON,
			blockersJSON,
			selectedRolesJSON,
			params.ReviewState,
			formatTime(now),
			formatTime(now),
		); err != nil {
			return err
		}

		record, err := scanPullRequestHandoff(tx.QueryRowContext(ctx, `
			SELECT id, project_id, provider, repo, number, url, state, issue_url, branch, title, summary, tests_json, risks_json, blockers_json, selected_roles_json, review_state, created_at, updated_at
			FROM pull_request_handoffs
			WHERE project_id = ? AND issue_url = ? AND branch = ? AND provider = ? AND repo = ? AND number = ?
		`, params.ProjectID, params.IssueURL, params.Branch, params.Provider, params.Repo, params.Number))
		if err != nil {
			return err
		}
		handoff = record
		return nil
	})

	return handoff, err
}

func (store *Store) ListPullRequestHandoffs(ctx context.Context, params ListPullRequestHandoffsParams) ([]PullRequestHandoff, error) {
	query := `
		SELECT id, project_id, provider, repo, number, url, state, issue_url, branch, title, summary, tests_json, risks_json, blockers_json, selected_roles_json, review_state, created_at, updated_at
		FROM pull_request_handoffs
		WHERE 1=1
	`
	args := []any{}
	if params.ProjectID != nil {
		query += " AND project_id = ?"
		args = append(args, *params.ProjectID)
	}
	if strings.TrimSpace(params.Repo) != "" {
		query += " AND repo = ?"
		args = append(args, strings.TrimSpace(params.Repo))
	}
	if strings.TrimSpace(params.ReviewState) != "" {
		query += " AND review_state = ?"
		args = append(args, strings.TrimSpace(params.ReviewState))
	}
	query += " ORDER BY updated_at DESC, id DESC"

	rows, err := store.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var handoffs []PullRequestHandoff
	for rows.Next() {
		handoff, err := scanPullRequestHandoff(rows)
		if err != nil {
			return nil, err
		}
		handoffs = append(handoffs, handoff)
	}
	return handoffs, rows.Err()
}

func (store *Store) UpsertPullRequestReviewResult(ctx context.Context, params UpsertPullRequestReviewResultParams) (PullRequestReviewResult, error) {
	now := store.now()
	var result PullRequestReviewResult
	commentsJSON := EncodeStringListJSON(params.Comments)
	blockersJSON := EncodeStringListJSON(params.Blockers)

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO pull_request_review_results (
				handoff_id,
				role,
				state,
				summary,
				comments_json,
				blockers_json,
				outcome,
				created_at,
				updated_at
			)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(handoff_id, role) DO UPDATE SET
				state = excluded.state,
				summary = excluded.summary,
				comments_json = excluded.comments_json,
				blockers_json = excluded.blockers_json,
				outcome = excluded.outcome,
				updated_at = excluded.updated_at
		`,
			params.HandoffID,
			params.Role,
			params.State,
			params.Summary,
			commentsJSON,
			blockersJSON,
			params.Outcome,
			formatTime(now),
			formatTime(now),
		); err != nil {
			return err
		}

		record, err := scanPullRequestReviewResult(tx.QueryRowContext(ctx, `
			SELECT id, handoff_id, role, state, summary, comments_json, blockers_json, outcome, created_at, updated_at
			FROM pull_request_review_results
			WHERE handoff_id = ? AND role = ?
		`, params.HandoffID, params.Role))
		if err != nil {
			return err
		}
		result = record
		return nil
	})

	return result, err
}

func (store *Store) ListPullRequestReviewResults(ctx context.Context, handoffID int64) ([]PullRequestReviewResult, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT id, handoff_id, role, state, summary, comments_json, blockers_json, outcome, created_at, updated_at
		FROM pull_request_review_results
		WHERE handoff_id = ?
		ORDER BY id
	`, handoffID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []PullRequestReviewResult
	for rows.Next() {
		result, err := scanPullRequestReviewResult(rows)
		if err != nil {
			return nil, err
		}
		results = append(results, result)
	}
	return results, rows.Err()
}

func (store *Store) RecordExternalGitHubIssueEvent(ctx context.Context, params RecordExternalGitHubIssueEventParams) error {
	now := store.now()
	return store.withTx(ctx, func(tx *sql.Tx) error {
		project, err := store.getProjectTx(ctx, tx, params.ProjectID)
		if err != nil {
			return err
		}
		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamExternalEvent,
			StreamID:   params.ExternalIssueID,
			EventType:  runtimeevents.EventExternalGitHubIssue,
			Scope:      project.Scope,
			ProjectID:  &params.ProjectID,
			Payload: runtimeevents.ExternalGitHubIssuePayload{
				Source:           "github_issue",
				Provider:         params.Provider,
				Repo:             params.Repo,
				Number:           params.Number,
				Action:           params.Action,
				Status:           params.Action,
				ProjectKey:       params.ProjectKey,
				ExternalEventKey: params.ExternalEventKey,
				ExternalIssueID:  params.ExternalIssueID,
				Title:            params.Title,
				URL:              params.URL,
				BodyHash:         params.BodyHash,
				LabelsJSON:       params.LabelsJSON,
			},
			OccurredAt: now,
		})
	})
}

func (store *Store) UpsertInitiative(ctx context.Context, params UpsertInitiativeParams) (Initiative, error) {
	now := store.now()
	var initiative Initiative

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		record, err := store.upsertInitiativeTx(ctx, tx, params, now)
		if err != nil {
			return err
		}
		initiative = record
		return nil
	})

	return initiative, err
}

func (store *Store) UpsertCompanion(ctx context.Context, params UpsertCompanionParams) (Companion, error) {
	now := store.now()
	var companion Companion

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		record, err := store.upsertCompanionTx(ctx, tx, params, now)
		if err != nil {
			return err
		}
		companion = record
		return nil
	})

	return companion, err
}

func (store *Store) EnsureCompanion(ctx context.Context, workspaceID int64, key string) error {
	now := store.now()
	return store.withTx(ctx, func(tx *sql.Tx) error {
		return store.ensureDefaultCompanionTx(ctx, tx, workspaceID, key, now)
	})
}

func (store *Store) EnsureDefaultCompanion(ctx context.Context, workspaceID int64, key string) error {
	return store.EnsureCompanion(ctx, workspaceID, key)
}

func (store *Store) RegisterManagedProject(ctx context.Context, params ManagedProjectRegistrationParams) (Project, error) {
	now := store.now()
	var project Project

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		workspace, err := store.ensureWorkspaceTx(ctx, tx, params.Workspace, now)
		if err != nil {
			return err
		}

		record, err := store.upsertProjectTx(ctx, tx, params.Project, now)
		if err != nil {
			return err
		}
		project = record

		_, err = store.upsertInitiativeTx(ctx, tx, UpsertInitiativeParams{
			WorkspaceID:     workspace.ID,
			Key:             project.Key,
			Title:           project.Name,
			Kind:            managedProjectInitiativeKind,
			Status:          managedProjectInitiativeStatus,
			Summary:         "",
			LinkedProjectID: &project.ID,
		}, now)
		return err
	})

	return project, err
}

func (store *Store) CreateWorkspace(ctx context.Context, params CreateWorkspaceParams) (Workspace, error) {
	now := store.now()
	var workspace Workspace

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			INSERT INTO workspaces (key, name, owner_ref, default_companion_key, status, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)
		`,
			params.Key,
			params.Name,
			params.OwnerRef,
			params.DefaultCompanionKey,
			params.Status,
			formatTime(now),
			formatTime(now),
		)
		if err != nil {
			return err
		}

		workspaceID, err := result.LastInsertId()
		if err != nil {
			return err
		}

		policyJSON := params.PolicyJSON
		if policyJSON == "" {
			policyJSON = `{}`
		}

		if _, err := tx.ExecContext(ctx, `
			INSERT INTO workspace_policies (workspace_id, policy_json, created_at, updated_at)
			VALUES (?, ?, ?, ?)
		`,
			workspaceID,
			policyJSON,
			formatTime(now),
			formatTime(now),
		); err != nil {
			return err
		}

		workspace = Workspace{
			ID:                  workspaceID,
			Key:                 params.Key,
			Name:                params.Name,
			OwnerRef:            params.OwnerRef,
			DefaultCompanionKey: params.DefaultCompanionKey,
			Status:              params.Status,
			PolicyJSON:          policyJSON,
			CreatedAt:           now,
			UpdatedAt:           now,
		}

		hasCompanionsTable, err := store.tableExistsTx(ctx, tx, "companions")
		if err != nil {
			return err
		}
		if hasCompanionsTable {
			if _, err := store.upsertCompanionTx(ctx, tx, defaultCompanionParams(workspace.ID, workspace.DefaultCompanionKey), now); err != nil {
				return err
			}
		}

		return nil
	})

	return workspace, err
}

func (store *Store) CreateTaskIntake(ctx context.Context, params CreateTaskIntakeParams) (TaskIntake, error) {
	now := store.now()
	var intake TaskIntake

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := store.getTaskTx(ctx, tx, params.TaskID); err != nil {
			return err
		}

		result, err := tx.ExecContext(ctx, `
			INSERT INTO task_intakes (task_id, source, intake_type, dedup_key, requested_by, payload_json, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)
		`,
			params.TaskID,
			params.Source,
			params.IntakeType,
			params.DedupKey,
			params.RequestedBy,
			params.PayloadJSON,
			formatTime(now),
		)
		if err != nil {
			return mapTaskIntakeError(err)
		}

		intakeID, err := result.LastInsertId()
		if err != nil {
			return err
		}

		intake = TaskIntake{
			ID:          intakeID,
			TaskID:      params.TaskID,
			Source:      params.Source,
			IntakeType:  params.IntakeType,
			DedupKey:    params.DedupKey,
			RequestedBy: params.RequestedBy,
			PayloadJSON: params.PayloadJSON,
			CreatedAt:   now,
		}

		return nil
	})

	return intake, err
}

func (store *Store) GetTaskIntake(ctx context.Context, intakeID int64) (TaskIntake, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT id, task_id, source, intake_type, dedup_key, requested_by, payload_json, created_at
		FROM task_intakes
		WHERE id = ?
	`, intakeID)
	return scanTaskIntake(row)
}

func (store *Store) CreateIntakeItem(ctx context.Context, params CreateIntakeItemParams) (IntakeItem, error) {
	now := store.now()
	receivedAt := params.ReceivedAt
	if receivedAt.IsZero() {
		receivedAt = now
	}
	sourceFactsJSON := params.SourceFactsJSON
	if strings.TrimSpace(sourceFactsJSON) == "" {
		sourceFactsJSON = "{}"
	}
	if !json.Valid([]byte(sourceFactsJSON)) {
		return IntakeItem{}, fmt.Errorf("source facts json must be valid JSON")
	}

	var item IntakeItem
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			INSERT INTO intake_items (
				workspace_id,
				source_family,
				external_object_id,
				event_kind,
				subject,
				dedupe_key,
				dedupe_recipe_version,
				source_facts_json,
				status,
				scope,
				scope_key,
				summary,
				conversation_transcript_id,
				canonical_intake_item_id,
				suppression_reason,
				routing_notes,
				received_at,
				created_at,
				updated_at
			)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			params.WorkspaceID,
			params.SourceFamily,
			params.ExternalObjectID,
			params.EventKind,
			params.Subject,
			params.DedupeKey,
			params.DedupeRecipeVersion,
			sourceFactsJSON,
			params.Status,
			params.Scope,
			params.ScopeKey,
			params.Summary,
			nullInt64(params.ConversationTranscriptID),
			nullInt64(params.CanonicalIntakeItemID),
			params.SuppressionReason,
			params.RoutingNotes,
			formatTime(receivedAt),
			formatTime(now),
			formatTime(now),
		)
		if err != nil {
			return err
		}

		itemID, err := result.LastInsertId()
		if err != nil {
			return err
		}

		item = IntakeItem{
			ID:                       itemID,
			WorkspaceID:              params.WorkspaceID,
			SourceFamily:             params.SourceFamily,
			ExternalObjectID:         params.ExternalObjectID,
			EventKind:                params.EventKind,
			Subject:                  params.Subject,
			DedupeKey:                params.DedupeKey,
			DedupeRecipeVersion:      params.DedupeRecipeVersion,
			SourceFactsJSON:          sourceFactsJSON,
			Status:                   params.Status,
			Scope:                    params.Scope,
			ScopeKey:                 params.ScopeKey,
			Summary:                  params.Summary,
			ConversationTranscriptID: params.ConversationTranscriptID,
			CanonicalIntakeItemID:    params.CanonicalIntakeItemID,
			SuppressionReason:        params.SuppressionReason,
			RoutingNotes:             params.RoutingNotes,
			ReceivedAt:               receivedAt,
			CreatedAt:                now,
			UpdatedAt:                now,
		}

		projectID, err := projectIDForIntakeScopeTx(ctx, tx, params.Scope, params.ScopeKey)
		if err != nil {
			return err
		}
		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamIntakeItem,
			StreamID:   itemID,
			EventType:  runtimeevents.EventIntakeItemCreated,
			Scope:      params.Scope,
			ProjectID:  projectID,
			Payload: runtimeevents.IntakeItemCreatedPayload{
				WorkspaceID:         params.WorkspaceID,
				SourceFamily:        params.SourceFamily,
				ExternalObjectID:    params.ExternalObjectID,
				EventKind:           params.EventKind,
				Subject:             params.Subject,
				DedupeKey:           params.DedupeKey,
				DedupeRecipeVersion: params.DedupeRecipeVersion,
				RequestedBy:         intakeSourceFact(sourceFactsJSON, "requested_by"),
				PayloadPolicy:       intakeSourceFact(sourceFactsJSON, "payload_policy"),
				Status:              params.Status,
				Scope:               params.Scope,
				ScopeKey:            params.ScopeKey,
			},
			OccurredAt: now,
		})
	})

	return item, err
}

func intakeSourceFact(sourceFactsJSON string, key string) string {
	var facts map[string]json.RawMessage
	if err := json.Unmarshal([]byte(sourceFactsJSON), &facts); err != nil {
		return ""
	}
	raw, ok := facts[key]
	if !ok {
		return ""
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return ""
	}
	return value
}

func (store *Store) CreateIntakeAttachment(ctx context.Context, params CreateIntakeAttachmentParams) (IntakeAttachment, error) {
	now := store.now()
	status := strings.TrimSpace(params.Status)
	if status == "" {
		status = "stored"
	}
	var attachment IntakeAttachment
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := store.getIntakeItemTx(ctx, tx, params.IntakeItemID); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `
			INSERT INTO intake_attachments (
				intake_item_id,
				kind,
				filename,
				content_type,
				size_bytes,
				sha256,
				status,
				bytes,
				created_at,
				updated_at
			)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			params.IntakeItemID,
			params.Kind,
			params.Filename,
			params.ContentType,
			params.SizeBytes,
			params.SHA256,
			status,
			params.Bytes,
			formatTime(now),
			formatTime(now),
		)
		if err != nil {
			return err
		}
		attachmentID, err := result.LastInsertId()
		if err != nil {
			return err
		}
		attachment = IntakeAttachment{
			ID:           attachmentID,
			IntakeItemID: params.IntakeItemID,
			Kind:         params.Kind,
			Filename:     params.Filename,
			ContentType:  params.ContentType,
			SizeBytes:    params.SizeBytes,
			SHA256:       params.SHA256,
			Status:       status,
			Bytes:        append([]byte(nil), params.Bytes...),
			CreatedAt:    now,
			UpdatedAt:    now,
		}
		return nil
	})
	return attachment, err
}

func (store *Store) ListIntakeAttachments(ctx context.Context, params ListIntakeAttachmentsParams) ([]IntakeAttachment, error) {
	query := `
		SELECT id, intake_item_id, kind, filename, content_type, size_bytes, sha256, status, bytes, created_at, updated_at
		FROM intake_attachments
		WHERE 1 = 1
	`
	var args []any
	if params.IntakeItemID != 0 {
		query += ` AND intake_item_id = ?`
		args = append(args, params.IntakeItemID)
	}
	query += ` ORDER BY id ASC`

	rows, err := store.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	attachments := make([]IntakeAttachment, 0)
	for rows.Next() {
		attachment, err := scanIntakeAttachment(rows)
		if err != nil {
			return nil, err
		}
		attachments = append(attachments, attachment)
	}
	return attachments, rows.Err()
}

func (store *Store) ListIntakeItems(ctx context.Context, params ListIntakeItemsParams) ([]IntakeItem, error) {
	query := `
		SELECT id, workspace_id, source_family, external_object_id, event_kind, subject, dedupe_key,
			dedupe_recipe_version, source_facts_json, status, scope, scope_key, summary,
			conversation_transcript_id, canonical_intake_item_id, goal_id, suppression_reason, routing_notes,
			received_at, created_at, updated_at
		FROM intake_items
		WHERE 1 = 1
	`
	var args []any
	if params.WorkspaceID != "" {
		query += ` AND workspace_id = ?`
		args = append(args, params.WorkspaceID)
	}
	if params.Status != "" {
		query += ` AND status = ?`
		args = append(args, params.Status)
	}
	if params.Scope != "" {
		query += ` AND scope = ?`
		args = append(args, params.Scope)
	}
	if params.ScopeKey != "" {
		query += ` AND scope_key = ?`
		args = append(args, params.ScopeKey)
	}
	query += ` ORDER BY id ASC`

	rows, err := store.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]IntakeItem, 0)
	for rows.Next() {
		item, err := scanIntakeItem(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (store *Store) GetIntakeItem(ctx context.Context, id int64) (IntakeItem, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT id, workspace_id, source_family, external_object_id, event_kind, subject, dedupe_key,
			dedupe_recipe_version, source_facts_json, status, scope, scope_key, summary,
			conversation_transcript_id, canonical_intake_item_id, goal_id, suppression_reason, routing_notes,
			received_at, created_at, updated_at
		FROM intake_items
		WHERE id = ?
	`, id)
	return scanIntakeItem(row)
}

func (store *Store) ProcessIntakeItem(ctx context.Context, params ProcessIntakeItemParams) (IntakeItem, error) {
	now := store.now()
	var item IntakeItem
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		existing, err := store.getIntakeItemTx(ctx, tx, params.ID)
		if err != nil {
			return err
		}
		projectID, err := projectIDForIntakeScopeTx(ctx, tx, existing.Scope, existing.ScopeKey)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE intake_items
			SET status = ?, summary = ?, canonical_intake_item_id = ?, goal_id = ?, suppression_reason = ?, routing_notes = ?, updated_at = ?
			WHERE id = ?
		`,
			params.Status,
			params.Summary,
			nullInt64(params.CanonicalIntakeItemID),
			nullInt64(params.GoalID),
			params.SuppressionReason,
			params.RoutingNotes,
			formatTime(now),
			params.ID,
		); err != nil {
			return err
		}
		for _, processingEvent := range params.Events {
			payload := processingEvent.Payload
			if payload == nil {
				payload = runtimeevents.IntakeProcessingPayload{
					IntakeItemID:      params.ID,
					Status:            params.Status,
					Stage:             processingEvent.Stage,
					Result:            processingEvent.Result,
					CanonicalIntakeID: params.CanonicalIntakeItemID,
				}
			}
			if err := appendEventTx(ctx, tx, eventInsert{
				StreamType: runtimeevents.StreamIntakeItem,
				StreamID:   params.ID,
				EventType:  processingEvent.Type,
				Scope:      existing.Scope,
				ProjectID:  projectID,
				Payload:    payload,
				OccurredAt: now,
			}); err != nil {
				return err
			}
		}
		item, err = store.getIntakeItemTx(ctx, tx, params.ID)
		return err
	})
	return item, err
}

func (store *Store) LinkIntakeItemGoal(ctx context.Context, intakeItemID int64, goalID int64) (IntakeItem, error) {
	if intakeItemID <= 0 {
		return IntakeItem{}, fmt.Errorf("intake item id is required")
	}
	if goalID <= 0 {
		return IntakeItem{}, fmt.Errorf("goal id is required")
	}
	now := store.now()
	var item IntakeItem
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := store.getGoalTx(ctx, tx, goalID); err != nil {
			return err
		}
		if _, err := store.getIntakeItemTx(ctx, tx, intakeItemID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE intake_items
			SET goal_id = ?, updated_at = ?
			WHERE id = ?
		`, goalID, formatTime(now), intakeItemID); err != nil {
			return err
		}
		linked, err := store.getIntakeItemTx(ctx, tx, intakeItemID)
		if err != nil {
			return err
		}
		item = linked
		return nil
	})
	return item, err
}

func (store *Store) ReviewIntakeItem(ctx context.Context, params ReviewIntakeItemParams) (IntakeItem, error) {
	now := store.now()
	var item IntakeItem
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		existing, err := store.getIntakeItemTx(ctx, tx, params.ID)
		if err != nil {
			return err
		}
		projectID, err := projectIDForIntakeScopeTx(ctx, tx, existing.Scope, existing.ScopeKey)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE intake_items
			SET status = ?, summary = ?, routing_notes = ?, updated_at = ?
			WHERE id = ?
		`,
			params.Status,
			params.Summary,
			params.RoutingNotes,
			formatTime(now),
			params.ID,
		); err != nil {
			return err
		}
		if err := appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamIntakeItem,
			StreamID:   params.ID,
			EventType:  params.EventType,
			Scope:      existing.Scope,
			ProjectID:  projectID,
			TaskID:     params.WorkItemID,
			Payload: runtimeevents.IntakeReviewDecisionPayload{
				IntakeItemID:      params.ID,
				Decision:          params.Decision,
				Status:            params.Status,
				PreviousStatus:    existing.Status,
				WorkCreated:       params.WorkCreated,
				ApprovalRequired:  params.ApprovalRequired,
				PolicyDecision:    params.PolicyDecision,
				PolicyReason:      params.PolicyReason,
				WorkItemID:        params.WorkItemID,
				WorkItemKey:       params.WorkItemKey,
				GoalID:            params.GoalID,
				GoalStatus:        params.GoalStatus,
				CanonicalIntakeID: existing.CanonicalIntakeItemID,
			},
			OccurredAt: now,
		}); err != nil {
			return err
		}
		item, err = store.getIntakeItemTx(ctx, tx, params.ID)
		return err
	})
	return item, err
}

func (store *Store) UpsertAutomationTrigger(ctx context.Context, params UpsertAutomationTriggerParams) (AutomationTrigger, error) {
	now := store.now()
	params = normalizeAutomationTriggerParams(params)
	if !json.Valid([]byte(params.RuleJSON)) {
		return AutomationTrigger{}, fmt.Errorf("automation trigger rule json must be valid JSON")
	}

	var trigger AutomationTrigger
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		existing, err := store.getAutomationTriggerByWorkspaceKeyQuery(ctx, tx, params.WorkspaceID, params.Key)
		switch {
		case err == sql.ErrNoRows:
			result, err := tx.ExecContext(ctx, `
				INSERT INTO automation_triggers (
					workspace_id, key, project_id, initiative_key, kind, status, rule_json, rule_summary,
					work_item_title, next_eligible_at, created_at, updated_at
				)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			`,
				params.WorkspaceID,
				params.Key,
				params.ProjectID,
				params.InitiativeKey,
				params.Kind,
				params.Status,
				params.RuleJSON,
				params.RuleSummary,
				params.WorkItemTitle,
				nullTime(params.NextEligibleAt),
				formatTime(now),
				formatTime(now),
			)
			if err != nil {
				return err
			}
			triggerID, err := result.LastInsertId()
			if err != nil {
				return err
			}
			trigger, err = store.getAutomationTriggerByIDQuery(ctx, tx, triggerID)
			if err != nil {
				return err
			}
			eventScope := store.automationTriggerEventScopeTx(ctx, tx, trigger)
			return appendEventTx(ctx, tx, eventInsert{
				StreamType: runtimeevents.StreamAutomationTrigger,
				StreamID:   trigger.ID,
				EventType:  runtimeevents.EventAutomationTriggerCreated,
				Scope:      eventScope,
				ProjectID:  &trigger.ProjectID,
				Payload: runtimeevents.AutomationTriggerCreatedPayload{
					WorkspaceID:   trigger.WorkspaceID,
					Key:           trigger.Key,
					InitiativeKey: trigger.InitiativeKey,
					Kind:          trigger.Kind,
					Status:        trigger.Status,
				},
				OccurredAt: now,
			})
		case err != nil:
			return err
		default:
			if _, err := tx.ExecContext(ctx, `
				UPDATE automation_triggers
				SET project_id = ?, initiative_key = ?, kind = ?, status = ?, rule_json = ?, rule_summary = ?,
					work_item_title = ?, next_eligible_at = ?, updated_at = ?
				WHERE id = ?
			`,
				params.ProjectID,
				params.InitiativeKey,
				params.Kind,
				params.Status,
				params.RuleJSON,
				params.RuleSummary,
				params.WorkItemTitle,
				nullTime(params.NextEligibleAt),
				formatTime(now),
				existing.ID,
			); err != nil {
				return err
			}
			trigger, err = store.getAutomationTriggerByIDQuery(ctx, tx, existing.ID)
			return err
		}
	})
	return trigger, err
}

func (store *Store) GetAutomationTriggerByWorkspaceKey(ctx context.Context, workspaceID string, key string) (AutomationTrigger, error) {
	return store.getAutomationTriggerByWorkspaceKeyQuery(ctx, store.db, defaultString(workspaceID, "default"), strings.TrimSpace(key))
}

func (store *Store) ListAutomationTriggers(ctx context.Context, params ListAutomationTriggersParams) ([]AutomationTrigger, error) {
	query := automationTriggerSelectSQL() + ` WHERE 1 = 1`
	var args []any
	if params.WorkspaceID != "" {
		query += ` AND at.workspace_id = ?`
		args = append(args, params.WorkspaceID)
	}
	if params.Status != "" {
		query += ` AND at.status = ?`
		args = append(args, params.Status)
	}
	query += ` ORDER BY at.id ASC`
	return store.listAutomationTriggersQuery(ctx, query, args...)
}

func (store *Store) ListDueAutomationTriggers(ctx context.Context, now time.Time) ([]AutomationTrigger, error) {
	query := automationTriggerSelectSQL() + `
		WHERE at.status = 'enabled'
		  AND at.next_eligible_at IS NOT NULL
		  AND at.next_eligible_at <= ?
		ORDER BY at.next_eligible_at ASC, at.id ASC
	`
	return store.listAutomationTriggersQuery(ctx, query, formatTime(now.UTC()))
}

func (store *Store) FireAutomationTrigger(ctx context.Context, params FireAutomationTriggerParams) (FireAutomationTriggerResult, error) {
	now := store.now()
	workspaceID := defaultString(params.WorkspaceID, "default")
	key := strings.TrimSpace(params.Key)
	source := defaultString(params.Source, "manual")
	reason := defaultString(params.Reason, "manual")
	requestedBy := defaultString(params.RequestedBy, "operator")
	materializationKey := strings.Join([]string{workspaceID, key, source, reason}, ":")

	var result FireAutomationTriggerResult
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		trigger, err := store.getAutomationTriggerByWorkspaceKeyQuery(ctx, tx, workspaceID, key)
		if err != nil {
			return err
		}
		if trigger.Status != "enabled" {
			return fmt.Errorf("automation trigger %s is %s", trigger.Key, trigger.Status)
		}
		eventScope := store.automationTriggerEventScopeTx(ctx, tx, trigger)
		requestEnvelope := automationTriggerEnvelope(trigger, params, source, materializationKey, "not_started", now)

		if err := appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamAutomationTrigger,
			StreamID:   trigger.ID,
			EventType:  runtimeevents.EventAutomationTriggerFireRequested,
			Scope:      eventScope,
			ProjectID:  &trigger.ProjectID,
			Payload: runtimeevents.AutomationTriggerFireRequestedPayload{
				WorkspaceID:        trigger.WorkspaceID,
				Key:                trigger.Key,
				Source:             source,
				MaterializationKey: materializationKey,
				Reason:             reason,
				RequestedBy:        requestedBy,
				SourceEventID:      params.SourceEventID,
				SourceEventType:    params.SourceEventType,
				Envelope:           requestEnvelope,
			},
			OccurredAt: now,
		}); err != nil {
			return err
		}

		existing, err := store.getAutomationTriggerMaterializationTx(ctx, tx, trigger.ID, materializationKey)
		if err == nil {
			task, err := store.getTaskTx(ctx, tx, existing.TaskID)
			if err != nil {
				return err
			}
			if err := store.updateAutomationTriggerEvaluationTx(ctx, tx, trigger.ID, now, params.SetNextEligibleAt, params.NextEligibleAt); err != nil {
				return err
			}
			updated, err := store.getAutomationTriggerByIDQuery(ctx, tx, trigger.ID)
			if err != nil {
				return err
			}
			if err := appendAutomationTriggerEvaluatedEvent(ctx, tx, updated, eventScope, source, materializationKey, false, params, now); err != nil {
				return err
			}
			result = FireAutomationTriggerResult{
				Trigger:         updated,
				Materialization: existing,
				WorkItem:        task,
				CreatedWorkItem: false,
			}
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}

		var task Task
		createdWorkItem := true
		if params.ReuseTaskID != nil {
			var err error
			task, err = store.getTaskTx(ctx, tx, *params.ReuseTaskID)
			if err != nil {
				return err
			}
			if task.ProjectID != trigger.ProjectID {
				return fmt.Errorf("automation trigger %s cannot reuse task %d from project %d", trigger.Key, task.ID, task.ProjectID)
			}
			createdWorkItem = false
		} else {
			project, err := store.getProjectTx(ctx, tx, trigger.ProjectID)
			if err != nil {
				return err
			}
			task, err = store.createAutomationTriggerTaskTx(ctx, tx, trigger, project, materializationKey, params, now)
			if err != nil {
				return err
			}
			eventScope = project.Scope
		}
		materialization, err := store.createAutomationTriggerMaterializationTx(ctx, tx, trigger.ID, materializationKey, task.ID, reason, requestedBy, now)
		if err != nil {
			return err
		}
		if err := store.updateAutomationTriggerMaterializedTx(ctx, tx, trigger.ID, materializationKey, task.ID, now, params.SetNextEligibleAt, params.NextEligibleAt); err != nil {
			return err
		}
		updated, err := store.getAutomationTriggerByIDQuery(ctx, tx, trigger.ID)
		if err != nil {
			return err
		}
		if err := appendAutomationTriggerEvaluatedEvent(ctx, tx, updated, eventScope, source, materializationKey, createdWorkItem, params, now); err != nil {
			return err
		}
		materializedEnvelope := automationTriggerEnvelope(updated, params, source, materializationKey, "not_started", now)
		if err := appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamAutomationTrigger,
			StreamID:   updated.ID,
			EventType:  runtimeevents.EventAutomationTriggerMaterialized,
			Scope:      eventScope,
			ProjectID:  &updated.ProjectID,
			TaskID:     &task.ID,
			Payload: runtimeevents.AutomationTriggerMaterializedPayload{
				WorkspaceID:        updated.WorkspaceID,
				Key:                updated.Key,
				Source:             source,
				MaterializationKey: materializationKey,
				TaskID:             task.ID,
				TaskKey:            task.Key,
				RequestedBy:        requestedBy,
				SourceEventID:      params.SourceEventID,
				SourceEventType:    params.SourceEventType,
				Envelope:           materializedEnvelope,
			},
			OccurredAt: now,
		}); err != nil {
			return err
		}
		result = FireAutomationTriggerResult{
			Trigger:         updated,
			Materialization: materialization,
			WorkItem:        task,
			CreatedWorkItem: createdWorkItem,
		}
		return nil
	})
	return result, err
}

func (store *Store) RecordAutomationTriggerTest(ctx context.Context, params RecordAutomationTriggerTestParams) error {
	now := store.now()
	workspaceID := defaultString(params.WorkspaceID, "default")
	key := strings.TrimSpace(params.Key)
	return store.withTx(ctx, func(tx *sql.Tx) error {
		trigger, err := store.getAutomationTriggerByWorkspaceKeyQuery(ctx, tx, workspaceID, key)
		if err != nil {
			return err
		}
		eventScope := store.automationTriggerEventScopeTx(ctx, tx, trigger)
		payload := runtimeevents.AutomationTriggerTestedPayload{
			WorkspaceID:      trigger.WorkspaceID,
			Key:              trigger.Key,
			Decision:         strings.TrimSpace(params.Decision),
			Reason:           strings.TrimSpace(params.Reason),
			QuietHourEffect:  strings.TrimSpace(params.QuietHourEffect),
			BatchKey:         strings.TrimSpace(params.BatchKey),
			BatchWindow:      strings.TrimSpace(params.BatchWindow),
			ApprovalRequired: params.ApprovalRequired,
			RecoveryState:    strings.TrimSpace(params.RecoveryState),
			Mutates:          params.Mutates,
			Envelope: automationTriggerEnvelope(trigger, FireAutomationTriggerParams{
				WorkspaceID:      trigger.WorkspaceID,
				Key:              trigger.Key,
				Source:           defaultString(params.Source, "test"),
				Reason:           strings.TrimSpace(params.Reason),
				DueAt:            params.DueAt,
				SourceOccurredAt: params.SourceOccurredAt,
			}, defaultString(params.Source, "test"), strings.TrimSpace(params.MaterializationKey), strings.TrimSpace(params.RecoveryState), now),
		}
		if params.DueAt != nil {
			payload.DueAt = params.DueAt.UTC().Format(time.RFC3339)
		}
		if params.NextRun != nil {
			payload.NextRun = params.NextRun.UTC().Format(time.RFC3339)
		}
		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamAutomationTrigger,
			StreamID:   trigger.ID,
			EventType:  runtimeevents.EventAutomationTriggerTested,
			Scope:      eventScope,
			ProjectID:  &trigger.ProjectID,
			Payload:    payload,
			OccurredAt: now,
		})
	})
}

func (store *Store) RecordSchedulerTick(ctx context.Context, params RecordSchedulerTickParams) error {
	now := store.now()
	tickAt := params.Now.UTC()
	if tickAt.IsZero() {
		tickAt = now
	}
	scope := strings.TrimSpace(params.Scope)
	if scope == "" {
		scope = "runtime"
	}
	return store.withTx(ctx, func(tx *sql.Tx) error {
		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamScheduler,
			StreamID:   0,
			EventType:  runtimeevents.EventSchedulerTickEvaluated,
			Scope:      scope,
			ProjectID:  cloneInt64Ptr(params.ProjectID),
			Payload: runtimeevents.SchedulerTickEvaluatedPayload{
				Now:              tickAt.Format(time.RFC3339),
				DryRun:           params.DryRun,
				Mutates:          params.Mutates,
				Evaluated:        params.Evaluated,
				Materialized:     params.Materialized,
				Deferred:         params.Deferred,
				Errored:          params.Errored,
				WouldRun:         params.WouldRun,
				WouldDefer:       params.WouldDefer,
				WouldBatch:       params.WouldBatch,
				ApprovalRequired: params.ApprovalRequired,
				RecoveryRan:      params.RecoveryRan,
			},
			OccurredAt: now,
		})
	})
}

func (store *Store) DeferAutomationTrigger(ctx context.Context, params DeferAutomationTriggerParams) (AutomationTrigger, error) {
	now := store.now()
	var updated AutomationTrigger
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		trigger, err := store.getAutomationTriggerByWorkspaceKeyQuery(ctx, tx, defaultString(params.WorkspaceID, "default"), strings.TrimSpace(params.Key))
		if err != nil {
			return err
		}
		if trigger.Status != "enabled" {
			return fmt.Errorf("automation trigger %s is %s", trigger.Key, trigger.Status)
		}
		deferredUntil := params.DeferredUntil.UTC()
		if err := store.updateAutomationTriggerEvaluationTx(ctx, tx, trigger.ID, now, true, &deferredUntil); err != nil {
			return err
		}
		updated, err = store.getAutomationTriggerByIDQuery(ctx, tx, trigger.ID)
		if err != nil {
			return err
		}
		eventScope := store.automationTriggerEventScopeTx(ctx, tx, updated)
		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamAutomationTrigger,
			StreamID:   updated.ID,
			EventType:  runtimeevents.EventAutomationTriggerDeferred,
			Scope:      eventScope,
			ProjectID:  &updated.ProjectID,
			Payload: runtimeevents.AutomationTriggerDeferredPayload{
				WorkspaceID:   updated.WorkspaceID,
				Key:           updated.Key,
				Reason:        defaultString(params.Reason, "quiet_hours"),
				DueAt:         params.DueAt.UTC().Format(time.RFC3339),
				DeferredUntil: params.DeferredUntil.UTC().Format(time.RFC3339),
				Status:        updated.Status,
				Envelope: automationTriggerEnvelope(updated, FireAutomationTriggerParams{
					WorkspaceID: updated.WorkspaceID,
					Key:         updated.Key,
					Source:      "schedule",
					Reason:      defaultString(params.Reason, "quiet_hours"),
					DueAt:       &params.DueAt,
				}, "schedule", "", "deferred", now),
			},
			OccurredAt: now,
		})
	})
	return updated, err
}

func (store *Store) MarkAutomationTriggerErrored(ctx context.Context, params MarkAutomationTriggerErroredParams) (AutomationTrigger, error) {
	now := store.now()
	var updated AutomationTrigger
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		trigger, err := store.getAutomationTriggerByWorkspaceKeyQuery(ctx, tx, defaultString(params.WorkspaceID, "default"), strings.TrimSpace(params.Key))
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE automation_triggers
			SET status = 'errored', last_evaluated_at = ?, updated_at = ?
			WHERE id = ?
		`, formatTime(now), formatTime(now), trigger.ID); err != nil {
			return err
		}
		updated, err = store.getAutomationTriggerByIDQuery(ctx, tx, trigger.ID)
		if err != nil {
			return err
		}
		if trigger.Status != updated.Status {
			eventScope := store.automationTriggerEventScopeTx(ctx, tx, updated)
			if err := appendEventTx(ctx, tx, eventInsert{
				StreamType: runtimeevents.StreamAutomationTrigger,
				StreamID:   updated.ID,
				EventType:  runtimeevents.EventAutomationTriggerStatusChanged,
				Scope:      eventScope,
				ProjectID:  &updated.ProjectID,
				Payload: runtimeevents.AutomationTriggerStatusChangedPayload{
					WorkspaceID:    updated.WorkspaceID,
					Key:            updated.Key,
					PreviousStatus: trigger.Status,
					Status:         updated.Status,
					Reason:         params.Reason,
				},
				OccurredAt: now,
			}); err != nil {
				return err
			}
		}
		eventScope := store.automationTriggerEventScopeTx(ctx, tx, updated)
		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamAutomationTrigger,
			StreamID:   updated.ID,
			EventType:  runtimeevents.EventAutomationTriggerErrored,
			Scope:      eventScope,
			ProjectID:  &updated.ProjectID,
			Payload: runtimeevents.AutomationTriggerErroredPayload{
				WorkspaceID: updated.WorkspaceID,
				Key:         updated.Key,
				Reason:      params.Reason,
				Error:       params.Error,
				Envelope: automationTriggerEnvelope(updated, FireAutomationTriggerParams{
					WorkspaceID: updated.WorkspaceID,
					Key:         updated.Key,
					Source:      "evaluation",
					Reason:      params.Reason,
				}, "evaluation", "", "errored", now),
			},
			OccurredAt: now,
		})
	})
	return updated, err
}

func (store *Store) CreateMemoryEntry(ctx context.Context, params CreateMemoryEntryParams) (MemoryEntry, error) {
	now := store.now()
	params, err := normalizeCreateMemoryEntryParams(params)
	if err != nil {
		return MemoryEntry{}, err
	}

	var entry MemoryEntry
	err = store.withTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			INSERT INTO memory_entries (
				workspace_id,
				initiative_id,
				companion_id,
				task_id,
				run_id,
				entry_type,
				visibility_scope,
				retention_class,
				summary,
				content,
				metadata_json,
				created_at,
				updated_at
			)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			params.WorkspaceID,
			nullInt64(params.InitiativeID),
			nullInt64(params.CompanionID),
			nullInt64(params.TaskID),
			nullInt64(params.RunID),
			params.EntryType,
			params.VisibilityScope,
			params.RetentionClass,
			params.Summary,
			params.Content,
			params.MetadataJSON,
			formatTime(now),
			formatTime(now),
		)
		if err != nil {
			return err
		}

		entryID, err := result.LastInsertId()
		if err != nil {
			return err
		}

		entry = MemoryEntry{
			ID:              entryID,
			WorkspaceID:     params.WorkspaceID,
			InitiativeID:    cloneInt64Ptr(params.InitiativeID),
			CompanionID:     cloneInt64Ptr(params.CompanionID),
			TaskID:          cloneInt64Ptr(params.TaskID),
			RunID:           cloneInt64Ptr(params.RunID),
			EntryType:       params.EntryType,
			VisibilityScope: params.VisibilityScope,
			RetentionClass:  params.RetentionClass,
			Summary:         params.Summary,
			Content:         params.Content,
			MetadataJSON:    params.MetadataJSON,
			CreatedAt:       now,
			UpdatedAt:       now,
		}

		return nil
	})

	return entry, err
}

func (store *Store) ListMemoryEntries(ctx context.Context, params ListMemoryEntriesParams) ([]MemoryEntry, error) {
	if params.WorkspaceID <= 0 {
		return nil, fmt.Errorf("workspace ID is required")
	}

	limit := params.Limit
	if limit <= 0 {
		limit = 20
	}

	var query strings.Builder
	query.WriteString(`
		SELECT
			id,
			workspace_id,
			initiative_id,
			companion_id,
			task_id,
			run_id,
			entry_type,
			visibility_scope,
			retention_class,
			summary,
			content,
			metadata_json,
			created_at,
			updated_at
		FROM memory_entries
		WHERE workspace_id = ?
	`)

	args := []any{params.WorkspaceID}
	if params.InitiativeID != nil {
		query.WriteString(` AND initiative_id = ?`)
		args = append(args, *params.InitiativeID)
	}
	if params.CompanionID != nil {
		query.WriteString(` AND companion_id = ?`)
		args = append(args, *params.CompanionID)
	}
	if params.TaskID != nil {
		query.WriteString(` AND task_id = ?`)
		args = append(args, *params.TaskID)
	}
	if params.RunID != nil {
		query.WriteString(` AND run_id = ?`)
		args = append(args, *params.RunID)
	}
	if entryType := strings.TrimSpace(params.EntryType); entryType != "" {
		query.WriteString(` AND entry_type = ?`)
		args = append(args, entryType)
	}
	if visibilityScope := strings.TrimSpace(params.VisibilityScope); visibilityScope != "" {
		query.WriteString(` AND visibility_scope = ?`)
		args = append(args, visibilityScope)
	}
	if retentionClass := strings.TrimSpace(params.RetentionClass); retentionClass != "" {
		query.WriteString(` AND retention_class = ?`)
		args = append(args, retentionClass)
	}

	query.WriteString(` ORDER BY created_at DESC, id DESC LIMIT ?`)
	args = append(args, limit)

	rows, err := store.db.QueryContext(ctx, query.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var entries []MemoryEntry
	for rows.Next() {
		entry, err := scanMemoryEntry(rows)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}

	return entries, rows.Err()
}

func (store *Store) CreateTask(ctx context.Context, params CreateTaskParams) (Task, error) {
	now := store.now()
	var task Task
	acceptanceCriteria := NormalizeAcceptanceCriteria(params.AcceptanceCriteria)
	acceptanceCriteriaJSON := EncodeAcceptanceCriteriaJSON(acceptanceCriteria)
	artifactsJSON := normalizeArtifactsJSON(params.ArtifactsJSON)

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		project, err := store.getProjectTx(ctx, tx, params.ProjectID)
		if err != nil {
			return err
		}

		result, err := tx.ExecContext(ctx, `
			INSERT INTO tasks (
				project_id,
				key,
				title,
				acceptance_criteria_json,
				action_key,
				status,
				scope,
				requested_by,
				workspace_id,
				initiative_id,
				companion_id,
				follow_up_obligation_id,
				follow_up_occurrence_key,
				work_kind,
				execution_intent,
				execution_intent_source,
				current_run_id,
				summary,
				terminal_reason,
				artifacts_json,
				created_at,
				updated_at
			)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, '', '', ?, ?, ?)
		`,
			params.ProjectID,
			params.Key,
			params.Title,
			acceptanceCriteriaJSON,
			params.ActionKey,
			params.Status,
			params.Scope,
			params.RequestedBy,
			nullInt64(params.WorkspaceID),
			nullInt64(params.InitiativeID),
			nullInt64(params.CompanionID),
			nullInt64(params.FollowUpObligationID),
			nullIfEmpty(params.FollowUpOccurrenceKey),
			nullIfEmpty(params.WorkKind),
			params.ExecutionIntent,
			params.ExecutionIntentSource,
			artifactsJSON,
			formatTime(now),
			formatTime(now),
		)
		if err != nil && isMissingTaskExecutionIntentColumns(err) {
			if hasTaskExecutionIntent(params) {
				return fmt.Errorf("execution intent requires execution-intent task columns")
			}
			result, err = tx.ExecContext(ctx, `
				INSERT INTO tasks (
				project_id,
				key,
				title,
				action_key,
					status,
					scope,
					requested_by,
					workspace_id,
					initiative_id,
					companion_id,
					follow_up_obligation_id,
					follow_up_occurrence_key,
					work_kind,
					current_run_id,
					summary,
					terminal_reason,
					artifacts_json,
					created_at,
					updated_at
				)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, '', '', ?, ?, ?)
			`,
				params.ProjectID,
				params.Key,
				params.Title,
				params.ActionKey,
				params.Status,
				params.Scope,
				params.RequestedBy,
				nullInt64(params.WorkspaceID),
				nullInt64(params.InitiativeID),
				nullInt64(params.CompanionID),
				nullInt64(params.FollowUpObligationID),
				nullIfEmpty(params.FollowUpOccurrenceKey),
				nullIfEmpty(params.WorkKind),
				artifactsJSON,
				formatTime(now),
				formatTime(now),
			)
		}
		if err != nil && isMissingTaskAcceptanceCriteriaColumn(err) {
			if len(acceptanceCriteria) > 0 {
				return fmt.Errorf("acceptance criteria require acceptance-criteria task columns")
			}
			result, err = tx.ExecContext(ctx, `
				INSERT INTO tasks (
					project_id,
					key,
					title,
					action_key,
					status,
					scope,
					requested_by,
					workspace_id,
					initiative_id,
					companion_id,
					follow_up_obligation_id,
					follow_up_occurrence_key,
					work_kind,
					execution_intent,
					execution_intent_source,
					current_run_id,
					summary,
					terminal_reason,
					artifacts_json,
					created_at,
					updated_at
				)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, '', '', ?, ?, ?)
			`,
				params.ProjectID,
				params.Key,
				params.Title,
				params.ActionKey,
				params.Status,
				params.Scope,
				params.RequestedBy,
				nullInt64(params.WorkspaceID),
				nullInt64(params.InitiativeID),
				nullInt64(params.CompanionID),
				nullInt64(params.FollowUpObligationID),
				nullIfEmpty(params.FollowUpOccurrenceKey),
				nullIfEmpty(params.WorkKind),
				params.ExecutionIntent,
				params.ExecutionIntentSource,
				artifactsJSON,
				formatTime(now),
				formatTime(now),
			)
		}
		if err != nil && isMissingTaskExecutionIntentColumns(err) {
			if hasTaskExecutionIntent(params) {
				return fmt.Errorf("execution intent requires execution-intent task columns")
			}
			result, err = tx.ExecContext(ctx, `
				INSERT INTO tasks (
					project_id,
					key,
					title,
					action_key,
					status,
					scope,
					requested_by,
					workspace_id,
					initiative_id,
					companion_id,
					follow_up_obligation_id,
					follow_up_occurrence_key,
					work_kind,
					current_run_id,
					summary,
					terminal_reason,
					artifacts_json,
					created_at,
					updated_at
				)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, '', '', ?, ?, ?)
			`,
				params.ProjectID,
				params.Key,
				params.Title,
				params.ActionKey,
				params.Status,
				params.Scope,
				params.RequestedBy,
				nullInt64(params.WorkspaceID),
				nullInt64(params.InitiativeID),
				nullInt64(params.CompanionID),
				nullInt64(params.FollowUpObligationID),
				nullIfEmpty(params.FollowUpOccurrenceKey),
				nullIfEmpty(params.WorkKind),
				artifactsJSON,
				formatTime(now),
				formatTime(now),
			)
		}
		if err != nil && isMissingTaskFollowUpColumns(err) {
			if hasTaskFollowUpProvenance(params) {
				return fmt.Errorf("follow-up provenance requires follow-up task columns")
			}
			result, err = tx.ExecContext(ctx, `
				INSERT INTO tasks (
				project_id,
				key,
				title,
				action_key,
					status,
					scope,
					requested_by,
					workspace_id,
					initiative_id,
					companion_id,
					work_kind,
					current_run_id,
					summary,
					terminal_reason,
					artifacts_json,
					created_at,
					updated_at
				)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, '', '', ?, ?, ?)
			`,
				params.ProjectID,
				params.Key,
				params.Title,
				params.ActionKey,
				params.Status,
				params.Scope,
				params.RequestedBy,
				nullInt64(params.WorkspaceID),
				nullInt64(params.InitiativeID),
				nullInt64(params.CompanionID),
				nullIfEmpty(params.WorkKind),
				artifactsJSON,
				formatTime(now),
				formatTime(now),
			)
		}
		if err != nil {
			return err
		}

		taskID, err := result.LastInsertId()
		if err != nil {
			return err
		}

		task = Task{
			ID:                    taskID,
			ProjectID:             params.ProjectID,
			Key:                   params.Key,
			Title:                 params.Title,
			AcceptanceCriteria:    acceptanceCriteria,
			ActionKey:             params.ActionKey,
			Status:                params.Status,
			Scope:                 params.Scope,
			RequestedBy:           params.RequestedBy,
			WorkspaceID:           params.WorkspaceID,
			InitiativeID:          params.InitiativeID,
			CompanionID:           params.CompanionID,
			FollowUpObligationID:  params.FollowUpObligationID,
			FollowUpOccurrenceKey: params.FollowUpOccurrenceKey,
			WorkKind:              params.WorkKind,
			ExecutionIntent:       params.ExecutionIntent,
			ExecutionIntentSource: params.ExecutionIntentSource,
			ArtifactsJSON:         artifactsJSON,
			NextEligibleAt:        time.Time{},
			Priority:              100,
			LastError:             "",
			RetryCount:            0,
			MaxAttempts:           3,
			BlockedReason:         "",
			CreatedAt:             now,
			UpdatedAt:             now,
		}

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamTask,
			StreamID:   task.ID,
			EventType:  runtimeevents.EventTaskCreated,
			Scope:      task.Scope,
			ProjectID:  &project.ID,
			TaskID:     &task.ID,
			Payload: runtimeevents.TaskCreatedPayload{
				Key:                   task.Key,
				Title:                 task.Title,
				ActionKey:             task.ActionKey,
				Status:                task.Status,
				Scope:                 task.Scope,
				RequestedBy:           task.RequestedBy,
				NextEligibleAt:        formatTime(task.NextEligibleAt),
				Priority:              task.Priority,
				RetryCount:            task.RetryCount,
				MaxAttempts:           task.MaxAttempts,
				LastError:             task.LastError,
				BlockedReason:         task.BlockedReason,
				ExecutionIntent:       task.ExecutionIntent,
				ExecutionIntentSource: task.ExecutionIntentSource,
			},
			OccurredAt: now,
		})
	})

	return task, err
}

func (store *Store) UpdateTaskAcceptanceCriteria(ctx context.Context, taskID int64, criteria []string) (Task, error) {
	now := store.now()
	var task Task
	normalized := NormalizeAcceptanceCriteria(criteria)
	criteriaJSON := EncodeAcceptanceCriteriaJSON(normalized)

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		current, err := store.getTaskTx(ctx, tx, taskID)
		if err != nil {
			return err
		}
		if EncodeAcceptanceCriteriaJSON(current.AcceptanceCriteria) == criteriaJSON {
			task = current
			return nil
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE tasks
			SET acceptance_criteria_json = ?, updated_at = ?
			WHERE id = ?
		`, criteriaJSON, formatTime(now), taskID); err != nil {
			return err
		}
		current.AcceptanceCriteria = normalized
		current.UpdatedAt = now
		task = current
		return nil
	})

	return task, err
}

func (store *Store) UpdateTaskStatus(ctx context.Context, params UpdateTaskStatusParams) (Task, error) {
	now := store.now()
	var task Task
	artifactsJSON := normalizeArtifactsJSON(params.ArtifactsJSON)

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		current, err := store.getTaskTx(ctx, tx, params.TaskID)
		if err != nil {
			return err
		}
		if current.Status == params.Status {
			if current.Summary == params.Summary && current.TerminalReason == params.TerminalReason && current.ArtifactsJSON == artifactsJSON {
				task = current
				return nil
			}
			if _, err := tx.ExecContext(ctx, `
				UPDATE tasks
				SET summary = ?, terminal_reason = ?, artifacts_json = ?, updated_at = ?
				WHERE id = ?
			`, params.Summary, params.TerminalReason, artifactsJSON, formatTime(now), params.TaskID); err != nil {
				return err
			}
			current.Summary = params.Summary
			current.TerminalReason = params.TerminalReason
			current.ArtifactsJSON = artifactsJSON
			current.UpdatedAt = now
			task = current
			return nil
		}
		if len(params.AllowedCurrentStatuses) > 0 && !containsString(params.AllowedCurrentStatuses, current.Status) {
			return fmt.Errorf("task %d cannot transition from %s to %s", params.TaskID, current.Status, params.Status)
		}
		previousStatus := current.Status

		if _, err := tx.ExecContext(ctx, `
			UPDATE tasks
			SET status = ?, summary = ?, terminal_reason = ?, artifacts_json = ?, updated_at = ?
			WHERE id = ?
		`, params.Status, params.Summary, params.TerminalReason, artifactsJSON, formatTime(now), params.TaskID); err != nil {
			return err
		}

		current.Status = params.Status
		current.Summary = params.Summary
		current.TerminalReason = params.TerminalReason
		current.ArtifactsJSON = artifactsJSON
		current.UpdatedAt = now
		task = current

		projectID := task.ProjectID
		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamTask,
			StreamID:   task.ID,
			EventType:  runtimeevents.EventTaskStatusChanged,
			Scope:      task.Scope,
			ProjectID:  &projectID,
			TaskID:     &task.ID,
			Payload: runtimeevents.TaskStatusChangedPayload{
				PreviousStatus: previousStatus,
				Status:         params.Status,
				Summary:        task.Summary,
				TerminalReason: task.TerminalReason,
				ArtifactsJSON:  task.ArtifactsJSON,
			},
			OccurredAt: now,
		})
	})

	return task, err
}

func (store *Store) UpdateTaskQueueState(ctx context.Context, params UpdateTaskQueueStateParams) (Task, error) {
	var task Task
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		updated, err := store.updateTaskQueueStateTx(ctx, tx, params)
		if err != nil {
			return err
		}
		task = updated
		return nil
	})
	return task, err
}

func (store *Store) UpdateTaskExecutionIntent(ctx context.Context, params UpdateTaskExecutionIntentParams) (Task, error) {
	var task Task
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		current, err := store.getTaskTx(ctx, tx, params.TaskID)
		if err != nil {
			return err
		}
		intent := strings.TrimSpace(params.ExecutionIntent)
		source := strings.TrimSpace(params.ExecutionIntentSource)
		now := store.now()
		if _, err := tx.ExecContext(ctx, `
			UPDATE tasks
			SET execution_intent = ?, execution_intent_source = ?, updated_at = ?
			WHERE id = ?
		`, intent, source, formatTime(now), params.TaskID); err != nil {
			return err
		}
		updated, err := store.getTaskTx(ctx, tx, params.TaskID)
		if err != nil {
			return err
		}
		if err := appendTaskQueueStateChangedEventTx(ctx, tx, current, updated, now); err != nil {
			return err
		}
		task = updated
		return nil
	})
	return task, err
}

func (store *Store) UpdateTaskFactoryProfile(ctx context.Context, params UpdateTaskFactoryProfileParams) (Task, error) {
	var task Task
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		current, err := store.getTaskTx(ctx, tx, params.TaskID)
		if err != nil {
			return err
		}
		workKind := strings.TrimSpace(params.WorkKind)
		artifactsJSON := normalizeArtifactsJSON(params.ArtifactsJSON)
		intent := strings.TrimSpace(params.ExecutionIntent)
		source := strings.TrimSpace(params.ExecutionIntentSource)
		now := store.now()
		if _, err := tx.ExecContext(ctx, `
			UPDATE tasks
			SET work_kind = ?, artifacts_json = ?, execution_intent = ?, execution_intent_source = ?, updated_at = ?
			WHERE id = ?
		`, nullIfEmpty(workKind), artifactsJSON, intent, source, formatTime(now), params.TaskID); err != nil {
			return err
		}
		updated, err := store.getTaskTx(ctx, tx, params.TaskID)
		if err != nil {
			return err
		}
		if err := appendTaskQueueStateChangedEventTx(ctx, tx, current, updated, now); err != nil {
			return err
		}
		task = updated
		return nil
	})
	return task, err
}

func (store *Store) updateTaskQueueStateTx(ctx context.Context, tx *sql.Tx, params UpdateTaskQueueStateParams) (Task, error) {
	current, err := store.getTaskTx(ctx, tx, params.TaskID)
	if err != nil {
		return Task{}, err
	}

	now := store.now()
	if _, err := tx.ExecContext(ctx, `
		UPDATE tasks
		SET status = ?, next_eligible_at = ?, priority = ?, last_error = ?, retry_count = ?, max_attempts = ?, blocked_reason = ?, updated_at = ?
		WHERE id = ?
	`,
		params.Status,
		formatTime(params.NextEligibleAt),
		params.Priority,
		params.LastError,
		params.RetryCount,
		params.MaxAttempts,
		params.BlockedReason,
		formatTime(now),
		params.TaskID,
	); err != nil {
		return Task{}, err
	}

	updated, err := store.getTaskTx(ctx, tx, params.TaskID)
	if err != nil {
		return Task{}, err
	}
	if current.Status == "blocked" && updated.Status != "blocked" {
		if err := supersedeActiveTaskWakePacketsTx(ctx, tx, current.ID); err != nil {
			return Task{}, err
		}
	}

	if err := appendTaskStatusChangedEventTx(ctx, tx, current, updated, nil, now); err != nil {
		return Task{}, err
	}
	if err := appendTaskQueueStateChangedEventTx(ctx, tx, current, updated, now); err != nil {
		return Task{}, err
	}

	return updated, nil
}

func (store *Store) BlockTask(ctx context.Context, params BlockTaskParams) (Task, error) {
	var task Task
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		now := store.now()
		current, err := store.getTaskTx(ctx, tx, params.TaskID)
		if err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE tasks
			SET status = ?, blocked_reason = ?, updated_at = ?
			WHERE id = ?
		`, "blocked", params.Reason, formatTime(now), params.TaskID); err != nil {
			return err
		}

		updated, err := store.getTaskTx(ctx, tx, params.TaskID)
		if err != nil {
			return err
		}
		if err := appendTaskStatusChangedEventTx(ctx, tx, current, updated, nil, now); err != nil {
			return err
		}
		if err := appendTaskQueueStateChangedEventTx(ctx, tx, current, updated, now); err != nil {
			return err
		}
		task = updated
		return nil
	})
	return task, err
}

func (store *Store) RequeueTaskAt(ctx context.Context, params RequeueTaskAtParams) (Task, error) {
	var task Task
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		now := store.now()
		current, err := store.getTaskTx(ctx, tx, params.TaskID)
		if err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE tasks
			SET status = ?, next_eligible_at = ?, blocked_reason = '', updated_at = ?
			WHERE id = ?
		`, "queued", formatTime(params.NextEligibleAt), formatTime(now), params.TaskID); err != nil {
			return err
		}

		updated, err := store.getTaskTx(ctx, tx, params.TaskID)
		if err != nil {
			return err
		}
		if current.Status == "blocked" && updated.Status != "blocked" {
			if err := supersedeActiveTaskWakePacketsTx(ctx, tx, current.ID); err != nil {
				return err
			}
		}
		if err := appendTaskStatusChangedEventTx(ctx, tx, current, updated, nil, now); err != nil {
			return err
		}
		if err := appendTaskQueueStateChangedEventTx(ctx, tx, current, updated, now); err != nil {
			return err
		}
		task = updated
		return nil
	})
	return task, err
}

func (store *Store) IncrementTaskRetry(ctx context.Context, params IncrementTaskRetryParams) (Task, error) {
	var task Task
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		now := store.now()
		current, err := store.getTaskTx(ctx, tx, params.TaskID)
		if err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE tasks
			SET status = ?, next_eligible_at = ?, last_error = ?, retry_count = retry_count + 1, blocked_reason = '', updated_at = ?
			WHERE id = ?
		`, "queued", formatTime(params.NextEligibleAt), params.LastError, formatTime(now), params.TaskID); err != nil {
			return err
		}

		updated, err := store.getTaskTx(ctx, tx, params.TaskID)
		if err != nil {
			return err
		}
		if err := appendTaskStatusChangedEventTx(ctx, tx, current, updated, nil, now); err != nil {
			return err
		}
		if err := appendTaskQueueStateChangedEventTx(ctx, tx, current, updated, now); err != nil {
			return err
		}
		if params.RecordDecision {
			if err := appendTaskRetryEvaluatedEventTx(ctx, tx, updated, taskRetryEventParams{
				Decision:               params.Decision,
				RetryEligible:          params.RetryEligible,
				RecoveryRecommendation: params.RecoveryRecommendation,
				Source:                 params.RetrySource,
				QueueID:                params.ReviewQueueID,
			}, now); err != nil {
				return err
			}
		}
		task = updated
		return nil
	})
	return task, err
}

func appendTaskStatusChangedEventTx(ctx context.Context, tx *sql.Tx, previous Task, updated Task, runID *int64, occurredAt time.Time) error {
	if previous.Status == updated.Status {
		return nil
	}

	projectID := updated.ProjectID
	return appendEventTx(ctx, tx, eventInsert{
		StreamType: runtimeevents.StreamTask,
		StreamID:   updated.ID,
		EventType:  runtimeevents.EventTaskStatusChanged,
		Scope:      updated.Scope,
		ProjectID:  &projectID,
		TaskID:     &updated.ID,
		RunID:      runID,
		Payload: runtimeevents.TaskStatusChangedPayload{
			PreviousStatus: previous.Status,
			Status:         updated.Status,
			Summary:        updated.Summary,
			TerminalReason: updated.TerminalReason,
			ArtifactsJSON:  updated.ArtifactsJSON,
		},
		OccurredAt: occurredAt,
	})
}

func (store *Store) RecordTaskDispatchRequested(ctx context.Context, task Task, executor string, attempt int) error {
	now := store.now()
	return store.withTx(ctx, func(tx *sql.Tx) error {
		projectID := task.ProjectID
		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamTask,
			StreamID:   task.ID,
			EventType:  runtimeevents.EventTaskDispatchRequested,
			Scope:      task.Scope,
			ProjectID:  &projectID,
			TaskID:     &task.ID,
			Payload: runtimeevents.TaskDispatchRequestedPayload{
				TaskID:                task.ID,
				Executor:              executor,
				Attempt:               attempt,
				Status:                task.Status,
				ExecutionIntent:       task.ExecutionIntent,
				ExecutionIntentSource: task.ExecutionIntentSource,
			},
			OccurredAt: now,
		})
	})
}

type RecordTaskRetryDecisionParams struct {
	Task                   Task
	Decision               string
	RetryEligible          bool
	RecoveryRecommendation string
	Source                 string
	QueueID                string
}

type RecordTaskRecoveryRecommendationParams struct {
	Task                   Task
	Decision               string
	RetryEligible          bool
	RecoveryRecommendation string
	Source                 string
}

func (store *Store) RecordTaskRetryDecision(ctx context.Context, params RecordTaskRetryDecisionParams) error {
	now := store.now()
	return store.withTx(ctx, func(tx *sql.Tx) error {
		return appendTaskRetryEvaluatedEventTx(ctx, tx, params.Task, taskRetryEventParams{
			Decision:               params.Decision,
			RetryEligible:          params.RetryEligible,
			RecoveryRecommendation: params.RecoveryRecommendation,
			Source:                 params.Source,
			QueueID:                params.QueueID,
		}, now)
	})
}

func (store *Store) RecordTaskRecoveryRecommendation(ctx context.Context, params RecordTaskRecoveryRecommendationParams) error {
	now := store.now()
	return store.withTx(ctx, func(tx *sql.Tx) error {
		projectID := params.Task.ProjectID
		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamTask,
			StreamID:   params.Task.ID,
			EventType:  runtimeevents.EventTaskRecoveryRecommended,
			Scope:      params.Task.Scope,
			ProjectID:  &projectID,
			TaskID:     &params.Task.ID,
			Payload: runtimeevents.TaskRecoveryRecommendedPayload{
				TaskID:                 params.Task.ID,
				Status:                 params.Task.Status,
				Source:                 params.Source,
				Decision:               params.Decision,
				RetryEligible:          params.RetryEligible,
				RetryCount:             params.Task.RetryCount,
				MaxAttempts:            params.Task.MaxAttempts,
				LastError:              params.Task.LastError,
				RecoveryRecommendation: params.RecoveryRecommendation,
			},
			OccurredAt: now,
		})
	})
}

func appendRunStatusChangedEventTx(ctx context.Context, tx *sql.Tx, task Task, previous Run, updated Run, occurredAt time.Time) error {
	if previous.Status == updated.Status {
		return nil
	}

	projectID := task.ProjectID
	return appendEventTx(ctx, tx, eventInsert{
		StreamType: runtimeevents.StreamRun,
		StreamID:   updated.ID,
		EventType:  runtimeevents.EventRunStatusChanged,
		Scope:      task.Scope,
		ProjectID:  &projectID,
		TaskID:     &task.ID,
		RunID:      &updated.ID,
		Payload: runtimeevents.RunStatusChangedPayload{
			PreviousStatus: previous.Status,
			Status:         updated.Status,
		},
		OccurredAt: occurredAt,
	})
}

func appendRunExecutionClaimedEventTx(ctx context.Context, tx *sql.Tx, task Task, previous Run, updated Run, actor string, occurredAt time.Time) error {
	projectID := task.ProjectID
	return appendEventTx(ctx, tx, eventInsert{
		StreamType: runtimeevents.StreamRun,
		StreamID:   updated.ID,
		EventType:  runtimeevents.EventRunExecutionClaimed,
		Scope:      task.Scope,
		ProjectID:  &projectID,
		TaskID:     &task.ID,
		RunID:      &updated.ID,
		Payload: runtimeevents.RunExecutionClaimedPayload{
			TaskID:         task.ID,
			PreviousStatus: previous.Status,
			Status:         updated.Status,
			Actor:          actor,
		},
		OccurredAt: occurredAt,
	})
}

func appendTaskQueueStateChangedEventTx(ctx context.Context, tx *sql.Tx, previous Task, updated Task, occurredAt time.Time) error {
	if previous.Status == updated.Status &&
		previous.NextEligibleAt.Equal(updated.NextEligibleAt) &&
		previous.Priority == updated.Priority &&
		previous.LastError == updated.LastError &&
		previous.RetryCount == updated.RetryCount &&
		previous.MaxAttempts == updated.MaxAttempts &&
		previous.BlockedReason == updated.BlockedReason &&
		previous.ExecutionIntent == updated.ExecutionIntent &&
		previous.ExecutionIntentSource == updated.ExecutionIntentSource {
		return nil
	}

	projectID := updated.ProjectID
	return appendEventTx(ctx, tx, eventInsert{
		StreamType: runtimeevents.StreamTask,
		StreamID:   updated.ID,
		EventType:  runtimeevents.EventTaskQueueStateChanged,
		Scope:      updated.Scope,
		ProjectID:  &projectID,
		TaskID:     &updated.ID,
		Payload: runtimeevents.TaskQueueStateChangedPayload{
			PreviousStatus:        previous.Status,
			Status:                updated.Status,
			NextEligibleAt:        formatTime(updated.NextEligibleAt),
			Priority:              updated.Priority,
			RetryCount:            updated.RetryCount,
			MaxAttempts:           updated.MaxAttempts,
			LastError:             updated.LastError,
			BlockedReason:         updated.BlockedReason,
			ExecutionIntent:       updated.ExecutionIntent,
			ExecutionIntentSource: updated.ExecutionIntentSource,
		},
		OccurredAt: occurredAt,
	})
}

type taskRetryEventParams struct {
	Decision               string
	RetryEligible          bool
	RecoveryRecommendation string
	Source                 string
	QueueID                string
}

func appendTaskRetryEvaluatedEventTx(ctx context.Context, tx *sql.Tx, task Task, params taskRetryEventParams, occurredAt time.Time) error {
	projectID := task.ProjectID
	return appendEventTx(ctx, tx, eventInsert{
		StreamType: runtimeevents.StreamTask,
		StreamID:   task.ID,
		EventType:  runtimeevents.EventTaskRetryEvaluated,
		Scope:      task.Scope,
		ProjectID:  &projectID,
		TaskID:     &task.ID,
		Payload: runtimeevents.TaskRetryEvaluatedPayload{
			TaskID:                 task.ID,
			Status:                 task.Status,
			Requested:              true,
			Source:                 params.Source,
			QueueID:                params.QueueID,
			Decision:               params.Decision,
			RetryEligible:          params.RetryEligible,
			RetryCount:             task.RetryCount,
			MaxAttempts:            task.MaxAttempts,
			NextEligibleAt:         formatTime(task.NextEligibleAt),
			LastError:              task.LastError,
			RecoveryRecommendation: params.RecoveryRecommendation,
		},
		OccurredAt: occurredAt,
	})
}

func (store *Store) AssignTaskWorkspace(ctx context.Context, taskID, workspaceID int64) (Task, error) {
	now := store.now()
	var task Task

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		current, err := store.getTaskTx(ctx, tx, taskID)
		if err != nil {
			return err
		}
		if current.WorkspaceID != nil {
			task = current
			return nil
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE tasks
			SET workspace_id = ?, updated_at = ?
			WHERE id = ? AND workspace_id IS NULL
		`, workspaceID, formatTime(now), taskID); err != nil {
			return err
		}

		current.WorkspaceID = &workspaceID
		current.UpdatedAt = now
		task = current
		return nil
	})

	return task, err
}

func (store *Store) StartRun(ctx context.Context, params StartRunParams) (Run, error) {
	now := store.now()
	var run Run

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		task, err := store.getTaskTx(ctx, tx, params.TaskID)
		if err != nil {
			return err
		}
		currentTask := task

		result, err := tx.ExecContext(ctx, `
			INSERT INTO runs (task_id, executor, status, attempt, started_at, finished_at, summary, terminal_reason, artifacts_json)
			VALUES (?, ?, ?, ?, ?, NULL, '', '', '[]')
		`,
			params.TaskID,
			params.Executor,
			params.Status,
			params.Attempt,
			formatTime(now),
		)
		if err != nil {
			return err
		}

		runID, err := result.LastInsertId()
		if err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE tasks
			SET current_run_id = ?, updated_at = ?
			WHERE id = ?
		`, runID, formatTime(now), params.TaskID); err != nil {
			return err
		}
		if params.TaskStatus != "" {
			if _, err := tx.ExecContext(ctx, `
				UPDATE tasks
				SET status = ?, blocked_reason = CASE WHEN ? = 'blocked' THEN blocked_reason ELSE '' END, updated_at = ?
				WHERE id = ?
			`, params.TaskStatus, params.TaskStatus, formatTime(now), params.TaskID); err != nil {
				return err
			}
		}

		run = Run{
			ID:            runID,
			TaskID:        params.TaskID,
			Executor:      params.Executor,
			Status:        params.Status,
			Attempt:       params.Attempt,
			StartedAt:     now,
			ArtifactsJSON: "[]",
		}

		projectID := task.ProjectID
		if err := appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamRun,
			StreamID:   run.ID,
			EventType:  runtimeevents.EventRunStarted,
			Scope:      task.Scope,
			ProjectID:  &projectID,
			TaskID:     &task.ID,
			RunID:      &run.ID,
			Payload: runtimeevents.RunStartedPayload{
				TaskID:   task.ID,
				Executor: run.Executor,
				Attempt:  run.Attempt,
				Status:   run.Status,
			},
			OccurredAt: now,
		}); err != nil {
			return err
		}
		if params.TaskStatus == "" {
			return nil
		}

		updatedTask, err := store.getTaskTx(ctx, tx, params.TaskID)
		if err != nil {
			return err
		}
		return appendTaskStatusChangedEventTx(ctx, tx, currentTask, updatedTask, &run.ID, now)
	})

	return run, err
}

func (store *Store) UpdateRunAndTaskStatus(ctx context.Context, params UpdateRunAndTaskStatusParams) (Task, Run, error) {
	now := store.now()
	var (
		task Task
		run  Run
	)

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		currentRun, currentTask, err := store.getRunWithTaskTx(ctx, tx, params.RunID)
		if err != nil {
			return err
		}
		previousRun := currentRun

		if _, err := tx.ExecContext(ctx, `
			UPDATE runs
			SET status = ?
			WHERE id = ?
		`, params.RunStatus, params.RunID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE tasks
			SET status = ?, current_run_id = ?, updated_at = ?
			WHERE id = ?
		`, params.TaskStatus, params.RunID, formatTime(now), currentTask.ID); err != nil {
			return err
		}

		updatedTask, err := store.getTaskTx(ctx, tx, currentTask.ID)
		if err != nil {
			return err
		}

		currentRun.Status = params.RunStatus
		if err := appendRunStatusChangedEventTx(ctx, tx, currentTask, previousRun, currentRun, now); err != nil {
			return err
		}
		if err := appendTaskStatusChangedEventTx(ctx, tx, currentTask, updatedTask, &currentRun.ID, now); err != nil {
			return err
		}

		task = updatedTask
		run = currentRun
		return nil
	})

	return task, run, err
}

func (store *Store) ClaimRunExecution(ctx context.Context, params ClaimRunExecutionParams) (Task, Run, bool, error) {
	now := store.now()
	actor := strings.TrimSpace(params.Actor)
	if actor == "" {
		actor = "operator"
	}
	var (
		task    Task
		run     Run
		claimed bool
	)

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		currentRun, currentTask, err := store.getRunWithTaskTx(ctx, tx, params.RunID)
		if err != nil {
			return err
		}
		if currentRun.TaskID != params.TaskID || currentTask.ID != params.TaskID {
			return sql.ErrNoRows
		}

		task = currentTask
		run = currentRun
		if currentTask.Status != "running" || currentTask.CurrentRunID == nil || *currentTask.CurrentRunID != currentRun.ID || currentRun.Status != "running" {
			return nil
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE runs
			SET status = ?
			WHERE id = ?
			  AND status = ?
		`, "executing", currentRun.ID, "running"); err != nil {
			return err
		}

		updatedRun := currentRun
		updatedRun.Status = "executing"
		if err := appendRunStatusChangedEventTx(ctx, tx, currentTask, currentRun, updatedRun, now); err != nil {
			return err
		}
		if err := appendRunExecutionClaimedEventTx(ctx, tx, currentTask, currentRun, updatedRun, actor, now); err != nil {
			return err
		}

		run = updatedRun
		claimed = true
		return nil
	})

	return task, run, claimed, err
}

func releaseActiveWorktreeLeaseByTaskRunTx(ctx context.Context, tx *sql.Tx, taskID int64, runID int64, now time.Time) error {
	row := tx.QueryRowContext(ctx, `
		SELECT id
		FROM worktree_leases
		WHERE task_id = ?
		  AND run_id = ?
		  AND state = 'active'
		ORDER BY id DESC
		LIMIT 1
	`, taskID, runID)

	var leaseID int64
	if err := row.Scan(&leaseID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}

	_, err := tx.ExecContext(ctx, `
		UPDATE worktree_leases
		SET state = ?, released_at = ?, updated_at = ?
		WHERE id = ?
	`, "released", formatTime(now), formatTime(now), leaseID)
	return err
}

func supersedeActiveTaskWakePacketsTx(ctx context.Context, tx *sql.Tx, taskID int64) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE context_packets
		SET status = 'superseded'
		WHERE task_id = ?
		  AND packet_scope = 'task_wake_packet'
		  AND status = 'active'
	`, taskID)
	return err
}

func (store *Store) FinishRun(ctx context.Context, params FinishRunParams) (Run, error) {
	now := store.now()
	var run Run
	artifactsJSON := normalizeArtifactsJSON(params.ArtifactsJSON)
	terminalReason := strings.TrimSpace(params.TerminalReason)

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		current, task, err := store.getRunWithTaskTx(ctx, tx, params.RunID)
		if err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE runs
			SET status = ?, finished_at = ?, summary = ?, terminal_reason = ?, artifacts_json = ?
			WHERE id = ?
		`, params.Status, formatTime(now), params.Summary, terminalReason, artifactsJSON, params.RunID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE tasks
			SET current_run_id = NULL, updated_at = ?
			WHERE id = ?
		`, formatTime(now), task.ID); err != nil {
			return err
		}

		current.Status = params.Status
		current.FinishedAt = &now
		current.Summary = params.Summary
		current.TerminalReason = terminalReason
		current.ArtifactsJSON = artifactsJSON
		run = current

		projectID := task.ProjectID
		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamRun,
			StreamID:   run.ID,
			EventType:  runtimeevents.EventRunFinished,
			Scope:      task.Scope,
			ProjectID:  &projectID,
			TaskID:     &task.ID,
			RunID:      &run.ID,
			Payload: runtimeevents.RunFinishedPayload{
				Status:         run.Status,
				Summary:        run.Summary,
				TerminalReason: run.TerminalReason,
				ArtifactsJSON:  run.ArtifactsJSON,
			},
			OccurredAt: now,
		})
	})

	return run, err
}

func (store *Store) FinishRunIfRunning(ctx context.Context, params FinishRunParams) (Run, bool, error) {
	now := store.now()
	var run Run
	finished := false

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		current, task, err := store.getRunWithTaskTx(ctx, tx, params.RunID)
		if err != nil {
			return err
		}
		run = current
		if current.Status != "running" || current.FinishedAt != nil {
			return nil
		}

		result, err := tx.ExecContext(ctx, `
			UPDATE runs
			SET status = ?, finished_at = ?, summary = ?, terminal_reason = ?, artifacts_json = ?
			WHERE id = ?
			  AND status = 'running'
			  AND finished_at IS NULL
		`,
			params.Status,
			formatTime(now),
			params.Summary,
			strings.TrimSpace(params.TerminalReason),
			normalizeArtifactsJSON(params.ArtifactsJSON),
			params.RunID,
		)
		if err != nil {
			return err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			run, _, err = store.getRunWithTaskTx(ctx, tx, params.RunID)
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE tasks
			SET current_run_id = NULL, updated_at = ?
			WHERE id = ?
			  AND current_run_id = ?
		`, formatTime(now), task.ID, params.RunID); err != nil {
			return err
		}

		current.Status = params.Status
		current.FinishedAt = &now
		current.Summary = params.Summary
		current.TerminalReason = strings.TrimSpace(params.TerminalReason)
		current.ArtifactsJSON = normalizeArtifactsJSON(params.ArtifactsJSON)
		run = current
		finished = true

		projectID := task.ProjectID
		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamRun,
			StreamID:   run.ID,
			EventType:  runtimeevents.EventRunFinished,
			Scope:      task.Scope,
			ProjectID:  &projectID,
			TaskID:     &task.ID,
			RunID:      &run.ID,
			Payload: runtimeevents.RunFinishedPayload{
				Status:         run.Status,
				Summary:        run.Summary,
				TerminalReason: run.TerminalReason,
				ArtifactsJSON:  run.ArtifactsJSON,
			},
			OccurredAt: now,
		})
	})

	return run, finished, err
}

func (store *Store) FinishRunAndSetTaskStatus(ctx context.Context, params FinishRunAndSetTaskStatusParams) (Task, Run, error) {
	now := store.now()
	var (
		task Task
		run  Run
	)
	artifactsJSON := normalizeArtifactsJSON(params.ArtifactsJSON)
	terminalReason := strings.TrimSpace(params.TerminalReason)

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		currentRun, currentTask, err := store.getRunWithTaskTx(ctx, tx, params.RunID)
		if err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE runs
			SET status = ?, finished_at = ?, summary = ?, terminal_reason = ?, artifacts_json = ?
			WHERE id = ?
		`, params.RunStatus, formatTime(now), params.Summary, terminalReason, artifactsJSON, params.RunID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE tasks
			SET status = ?, current_run_id = NULL, blocked_reason = CASE WHEN ? = 'blocked' THEN blocked_reason ELSE '' END, updated_at = ?
			WHERE id = ?
		`, params.TaskStatus, params.TaskStatus, formatTime(now), currentTask.ID); err != nil {
			return err
		}
		if err := releaseActiveWorktreeLeaseByTaskRunTx(ctx, tx, currentTask.ID, currentRun.ID, now); err != nil {
			return err
		}

		updatedTask, err := store.getTaskTx(ctx, tx, currentTask.ID)
		if err != nil {
			return err
		}

		currentRun.Status = params.RunStatus
		currentRun.FinishedAt = &now
		currentRun.Summary = params.Summary
		currentRun.TerminalReason = terminalReason
		currentRun.ArtifactsJSON = artifactsJSON

		projectID := currentTask.ProjectID
		if err := appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamRun,
			StreamID:   currentRun.ID,
			EventType:  runtimeevents.EventRunFinished,
			Scope:      currentTask.Scope,
			ProjectID:  &projectID,
			TaskID:     &currentTask.ID,
			RunID:      &currentRun.ID,
			Payload: runtimeevents.RunFinishedPayload{
				Status:         currentRun.Status,
				Summary:        currentRun.Summary,
				TerminalReason: currentRun.TerminalReason,
				ArtifactsJSON:  currentRun.ArtifactsJSON,
			},
			OccurredAt: now,
		}); err != nil {
			return err
		}
		if err := appendTaskStatusChangedEventTx(ctx, tx, currentTask, updatedTask, nil, now); err != nil {
			return err
		}

		task = updatedTask
		run = currentRun
		return nil
	})

	return task, run, err
}

func (store *Store) FailRunAndRetryTask(ctx context.Context, params FailRunAndRetryTaskParams) (Task, Run, error) {
	now := store.now()
	var (
		task Task
		run  Run
	)
	artifactsJSON := normalizeArtifactsJSON(params.ArtifactsJSON)
	terminalReason := strings.TrimSpace(params.TerminalReason)

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		currentRun, currentTask, err := store.getRunWithTaskTx(ctx, tx, params.RunID)
		if err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE runs
			SET status = ?, finished_at = ?, summary = ?, terminal_reason = ?, artifacts_json = ?
			WHERE id = ?
		`, "failed", formatTime(now), params.Summary, terminalReason, artifactsJSON, params.RunID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE tasks
			SET status = ?, current_run_id = NULL, next_eligible_at = ?, last_error = ?, retry_count = retry_count + 1, blocked_reason = '', updated_at = ?
			WHERE id = ?
		`, "queued", formatTime(params.NextEligibleAt), params.LastError, formatTime(now), currentTask.ID); err != nil {
			return err
		}
		if err := releaseActiveWorktreeLeaseByTaskRunTx(ctx, tx, currentTask.ID, currentRun.ID, now); err != nil {
			return err
		}

		updatedTask, err := store.getTaskTx(ctx, tx, currentTask.ID)
		if err != nil {
			return err
		}

		currentRun.Status = "failed"
		currentRun.FinishedAt = &now
		currentRun.Summary = params.Summary
		currentRun.TerminalReason = terminalReason
		currentRun.ArtifactsJSON = artifactsJSON

		projectID := currentTask.ProjectID
		if err := appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamRun,
			StreamID:   currentRun.ID,
			EventType:  runtimeevents.EventRunFinished,
			Scope:      currentTask.Scope,
			ProjectID:  &projectID,
			TaskID:     &currentTask.ID,
			RunID:      &currentRun.ID,
			Payload: runtimeevents.RunFinishedPayload{
				Status:         currentRun.Status,
				Summary:        currentRun.Summary,
				TerminalReason: currentRun.TerminalReason,
				ArtifactsJSON:  currentRun.ArtifactsJSON,
			},
			OccurredAt: now,
		}); err != nil {
			return err
		}
		if err := appendTaskStatusChangedEventTx(ctx, tx, currentTask, updatedTask, nil, now); err != nil {
			return err
		}
		if err := appendTaskQueueStateChangedEventTx(ctx, tx, currentTask, updatedTask, now); err != nil {
			return err
		}

		task = updatedTask
		run = currentRun
		return nil
	})

	return task, run, err
}

func (store *Store) InterruptRunAndRequeueTask(ctx context.Context, params InterruptRunAndRequeueTaskParams) (Task, Run, error) {
	now := store.now()
	var (
		task Task
		run  Run
	)

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		currentRun, currentTask, err := store.getRunWithTaskTx(ctx, tx, params.RunID)
		if err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE runs
			SET status = ?, finished_at = ?, summary = ?
			WHERE id = ?
		`, "interrupted", formatTime(now), params.Summary, params.RunID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE tasks
			SET status = ?, current_run_id = NULL, next_eligible_at = ?, blocked_reason = '', updated_at = ?
			WHERE id = ?
		`, "queued", formatTime(time.Time{}), formatTime(now), currentTask.ID); err != nil {
			return err
		}
		if err := releaseActiveWorktreeLeaseByTaskRunTx(ctx, tx, currentTask.ID, currentRun.ID, now); err != nil {
			return err
		}

		updatedTask, err := store.getTaskTx(ctx, tx, currentTask.ID)
		if err != nil {
			return err
		}

		currentRun.Status = "interrupted"
		currentRun.FinishedAt = &now
		currentRun.Summary = params.Summary

		projectID := currentTask.ProjectID
		if err := appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamRun,
			StreamID:   currentRun.ID,
			EventType:  runtimeevents.EventRunFinished,
			Scope:      currentTask.Scope,
			ProjectID:  &projectID,
			TaskID:     &currentTask.ID,
			RunID:      &currentRun.ID,
			Payload: runtimeevents.RunFinishedPayload{
				Status:         currentRun.Status,
				Summary:        currentRun.Summary,
				TerminalReason: currentRun.TerminalReason,
				ArtifactsJSON:  currentRun.ArtifactsJSON,
			},
			OccurredAt: now,
		}); err != nil {
			return err
		}
		if err := appendTaskStatusChangedEventTx(ctx, tx, currentTask, updatedTask, nil, now); err != nil {
			return err
		}
		if err := appendTaskQueueStateChangedEventTx(ctx, tx, currentTask, updatedTask, now); err != nil {
			return err
		}

		task = updatedTask
		run = currentRun
		return nil
	})

	return task, run, err
}

func (store *Store) RequestApproval(ctx context.Context, params RequestApprovalParams) (Approval, error) {
	now := store.now()
	var approval Approval

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		task, err := store.getTaskTx(ctx, tx, params.TaskID)
		if err != nil {
			return err
		}

		policySnapshotHash, runtimeSnapshotHash, err := store.approvalSnapshotHashesTx(ctx, tx, task, params.RunID)
		if err != nil {
			return err
		}

		result, err := tx.ExecContext(ctx, `
			INSERT INTO approvals (task_id, run_id, status, requested_at, resolved_at, decision_by, reason, policy_snapshot_hash, runtime_snapshot_hash)
			VALUES (?, ?, ?, ?, NULL, '', '', ?, ?)
		`,
			params.TaskID,
			nullInt64(params.RunID),
			params.Status,
			formatTime(now),
			policySnapshotHash,
			runtimeSnapshotHash,
		)
		if err != nil {
			return err
		}

		approvalID, err := result.LastInsertId()
		if err != nil {
			return err
		}

		approval = Approval{
			ID:                  approvalID,
			TaskID:              params.TaskID,
			RunID:               params.RunID,
			Status:              params.Status,
			RequestedAt:         now,
			PolicySnapshotHash:  policySnapshotHash,
			RuntimeSnapshotHash: runtimeSnapshotHash,
		}

		projectID := task.ProjectID
		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamApproval,
			StreamID:   approval.ID,
			EventType:  runtimeevents.EventApprovalRequested,
			Scope:      task.Scope,
			ProjectID:  &projectID,
			TaskID:     &task.ID,
			RunID:      params.RunID,
			Payload: runtimeevents.ApprovalRequestedPayload{
				TaskID:      task.ID,
				RunID:       params.RunID,
				Status:      approval.Status,
				RequestedBy: params.RequestedBy,
			},
			OccurredAt: now,
		})
	})

	return approval, err
}

func (store *Store) BlockTaskAndRequestApproval(ctx context.Context, params BlockTaskAndRequestApprovalParams) (Task, Approval, error) {
	now := store.now()
	var task Task
	var approval Approval

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		current, err := store.getTaskTx(ctx, tx, params.TaskID)
		if err != nil {
			return err
		}
		if current.Status == "completed" || current.Status == "failed" {
			return fmt.Errorf("task %d is already %s", params.TaskID, current.Status)
		}
		if current.Status == "blocked" {
			return fmt.Errorf("task %d is already %s", params.TaskID, current.Status)
		}

		previousStatus := current.Status
		if _, err := tx.ExecContext(ctx, `
			UPDATE tasks
			SET status = ?, blocked_reason = ?, updated_at = ?
			WHERE id = ?
		`, "blocked", "approval_required", formatTime(now), params.TaskID); err != nil {
			return err
		}

		task = current
		task.Status = "blocked"
		task.BlockedReason = "approval_required"
		task.UpdatedAt = now

		projectID := task.ProjectID
		if err := appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamTask,
			StreamID:   task.ID,
			EventType:  runtimeevents.EventTaskStatusChanged,
			Scope:      task.Scope,
			ProjectID:  &projectID,
			TaskID:     &task.ID,
			Payload: runtimeevents.TaskStatusChangedPayload{
				PreviousStatus: previousStatus,
				Status:         task.Status,
			},
			OccurredAt: now,
		}); err != nil {
			return err
		}

		policySnapshotHash, runtimeSnapshotHash, err := store.approvalSnapshotHashesTx(ctx, tx, task, params.RunID)
		if err != nil {
			return err
		}

		result, err := tx.ExecContext(ctx, `
			INSERT INTO approvals (task_id, run_id, status, requested_at, resolved_at, decision_by, reason, policy_snapshot_hash, runtime_snapshot_hash)
			VALUES (?, ?, ?, ?, NULL, '', '', ?, ?)
		`,
			params.TaskID,
			nullInt64(params.RunID),
			"pending",
			formatTime(now),
			policySnapshotHash,
			runtimeSnapshotHash,
		)
		if err != nil {
			return err
		}

		approvalID, err := result.LastInsertId()
		if err != nil {
			return err
		}

		approval = Approval{
			ID:                  approvalID,
			TaskID:              params.TaskID,
			RunID:               params.RunID,
			Status:              "pending",
			RequestedAt:         now,
			PolicySnapshotHash:  policySnapshotHash,
			RuntimeSnapshotHash: runtimeSnapshotHash,
		}

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamApproval,
			StreamID:   approval.ID,
			EventType:  runtimeevents.EventApprovalRequested,
			Scope:      task.Scope,
			ProjectID:  &projectID,
			TaskID:     &task.ID,
			RunID:      params.RunID,
			Payload: runtimeevents.ApprovalRequestedPayload{
				TaskID:      task.ID,
				RunID:       params.RunID,
				Status:      approval.Status,
				RequestedBy: params.RequestedBy,
			},
			OccurredAt: now,
		})
	})

	return task, approval, err
}

func (store *Store) BlockTaskAndRequestBrowserMutationApproval(ctx context.Context, params BlockTaskAndRequestBrowserMutationApprovalParams) (Task, Approval, BrowserMutationRequest, error) {
	now := store.now()
	var task Task
	var approval Approval
	var mutationRequest BrowserMutationRequest

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		current, err := store.getTaskTx(ctx, tx, params.TaskID)
		if err != nil {
			return err
		}
		if current.Status == "completed" || current.Status == "failed" {
			return fmt.Errorf("task %d is already %s", params.TaskID, current.Status)
		}
		if current.Status == "blocked" {
			return fmt.Errorf("task %d is already %s", params.TaskID, current.Status)
		}

		previousStatus := current.Status
		if _, err := tx.ExecContext(ctx, `
			UPDATE tasks
			SET status = ?, blocked_reason = ?, updated_at = ?
			WHERE id = ?
		`, "blocked", "approval_required", formatTime(now), params.TaskID); err != nil {
			return err
		}

		task = current
		task.Status = "blocked"
		task.BlockedReason = "approval_required"
		task.UpdatedAt = now

		projectID := task.ProjectID
		if err := appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamTask,
			StreamID:   task.ID,
			EventType:  runtimeevents.EventTaskStatusChanged,
			Scope:      task.Scope,
			ProjectID:  &projectID,
			TaskID:     &task.ID,
			Payload: runtimeevents.TaskStatusChangedPayload{
				PreviousStatus: previousStatus,
				Status:         task.Status,
			},
			OccurredAt: now,
		}); err != nil {
			return err
		}

		policySnapshotHash, runtimeSnapshotHash, err := store.approvalSnapshotHashesTx(ctx, tx, task, params.RunID)
		if err != nil {
			return err
		}

		result, err := tx.ExecContext(ctx, `
			INSERT INTO approvals (task_id, run_id, status, requested_at, resolved_at, decision_by, reason, policy_snapshot_hash, runtime_snapshot_hash)
			VALUES (?, ?, ?, ?, NULL, '', '', ?, ?)
		`,
			params.TaskID,
			nullInt64(params.RunID),
			"pending",
			formatTime(now),
			policySnapshotHash,
			runtimeSnapshotHash,
		)
		if err != nil {
			return err
		}

		approvalID, err := result.LastInsertId()
		if err != nil {
			return err
		}

		approval = Approval{
			ID:                  approvalID,
			TaskID:              params.TaskID,
			RunID:               params.RunID,
			Status:              "pending",
			RequestedAt:         now,
			PolicySnapshotHash:  policySnapshotHash,
			RuntimeSnapshotHash: runtimeSnapshotHash,
		}

		result, err = tx.ExecContext(ctx, `
			INSERT INTO browser_mutation_requests (approval_id, task_id, action_kind, allowed_domains_json, start_url, browser_session_id, payload_json, payload_hash, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			approval.ID,
			params.TaskID,
			params.ActionKind,
			params.AllowedDomainsJSON,
			params.StartURL,
			nullInt64(params.BrowserSessionID),
			params.PayloadJSON,
			params.PayloadHash,
			formatTime(now),
		)
		if err != nil {
			return err
		}
		mutationRequestID, err := result.LastInsertId()
		if err != nil {
			return err
		}
		mutationRequest = BrowserMutationRequest{
			ID:               mutationRequestID,
			ApprovalID:       approval.ID,
			TaskID:           params.TaskID,
			ActionKind:       params.ActionKind,
			AllowedDomains:   params.AllowedDomainsJSON,
			StartURL:         params.StartURL,
			BrowserSessionID: params.BrowserSessionID,
			PayloadJSON:      params.PayloadJSON,
			PayloadHash:      params.PayloadHash,
			CreatedAt:        now,
		}

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamApproval,
			StreamID:   approval.ID,
			EventType:  runtimeevents.EventApprovalRequested,
			Scope:      task.Scope,
			ProjectID:  &projectID,
			TaskID:     &task.ID,
			RunID:      params.RunID,
			Payload: runtimeevents.ApprovalRequestedPayload{
				TaskID:      task.ID,
				RunID:       params.RunID,
				Status:      approval.Status,
				RequestedBy: params.RequestedBy,
			},
			OccurredAt: now,
		})
	})

	return task, approval, mutationRequest, err
}

func (store *Store) AwaitApproval(ctx context.Context, params AwaitApprovalParams) (Task, Run, Approval, error) {
	now := store.now()
	var task Task
	var run Run
	var approval Approval
	artifactsJSON := normalizeArtifactsJSON(params.ArtifactsJSON)
	terminalReason := strings.TrimSpace(params.TerminalReason)

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		currentRun, currentTask, err := store.getRunWithTaskTx(ctx, tx, params.RunID)
		if err != nil {
			return err
		}
		if currentRun.TaskID != params.TaskID {
			return sql.ErrNoRows
		}
		if currentRun.Status != "running" || currentTask.CurrentRunID == nil || *currentTask.CurrentRunID != currentRun.ID {
			return sql.ErrNoRows
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE runs
			SET status = ?, finished_at = ?, summary = ?, terminal_reason = ?, artifacts_json = ?
			WHERE id = ?
		`, "interrupted", formatTime(now), params.Summary, terminalReason, artifactsJSON, currentRun.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE tasks
			SET status = ?, current_run_id = NULL, summary = ?, terminal_reason = ?, artifacts_json = ?, updated_at = ?
			WHERE id = ?
		`, "blocked", params.Summary, terminalReason, artifactsJSON, formatTime(now), currentTask.ID); err != nil {
			return err
		}

		currentRun.Status = "interrupted"
		currentRun.FinishedAt = &now
		currentRun.Summary = params.Summary
		currentRun.TerminalReason = terminalReason
		currentRun.ArtifactsJSON = artifactsJSON
		run = currentRun

		previousStatus := currentTask.Status
		currentTask.Status = "blocked"
		currentTask.CurrentRunID = nil
		currentTask.Summary = params.Summary
		currentTask.TerminalReason = terminalReason
		currentTask.ArtifactsJSON = artifactsJSON
		currentTask.UpdatedAt = now
		task = currentTask

		projectID := currentTask.ProjectID
		if err := appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamRun,
			StreamID:   run.ID,
			EventType:  runtimeevents.EventRunFinished,
			Scope:      currentTask.Scope,
			ProjectID:  &projectID,
			TaskID:     &currentTask.ID,
			RunID:      &run.ID,
			Payload: runtimeevents.RunFinishedPayload{
				Status:         run.Status,
				Summary:        run.Summary,
				TerminalReason: run.TerminalReason,
				ArtifactsJSON:  run.ArtifactsJSON,
			},
			OccurredAt: now,
		}); err != nil {
			return err
		}

		if err := appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamTask,
			StreamID:   task.ID,
			EventType:  runtimeevents.EventTaskStatusChanged,
			Scope:      task.Scope,
			ProjectID:  &projectID,
			TaskID:     &task.ID,
			Payload: runtimeevents.TaskStatusChangedPayload{
				PreviousStatus: previousStatus,
				Status:         task.Status,
				Summary:        task.Summary,
				TerminalReason: task.TerminalReason,
				ArtifactsJSON:  task.ArtifactsJSON,
			},
			OccurredAt: now,
		}); err != nil {
			return err
		}

		policySnapshotHash, runtimeSnapshotHash, err := store.approvalSnapshotHashesTx(ctx, tx, task, &currentRun.ID)
		if err != nil {
			return err
		}

		result, err := tx.ExecContext(ctx, `
			INSERT INTO approvals (task_id, run_id, status, requested_at, resolved_at, decision_by, reason, policy_snapshot_hash, runtime_snapshot_hash)
			VALUES (?, ?, ?, ?, NULL, '', '', ?, ?)
		`,
			currentTask.ID,
			currentRun.ID,
			"pending",
			formatTime(now),
			policySnapshotHash,
			runtimeSnapshotHash,
		)
		if err != nil {
			return err
		}

		approvalID, err := result.LastInsertId()
		if err != nil {
			return err
		}
		approval = Approval{
			ID:                  approvalID,
			TaskID:              currentTask.ID,
			RunID:               &currentRun.ID,
			Status:              "pending",
			RequestedAt:         now,
			PolicySnapshotHash:  policySnapshotHash,
			RuntimeSnapshotHash: runtimeSnapshotHash,
		}

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamApproval,
			StreamID:   approval.ID,
			EventType:  runtimeevents.EventApprovalRequested,
			Scope:      task.Scope,
			ProjectID:  &projectID,
			TaskID:     &task.ID,
			RunID:      &run.ID,
			Payload: runtimeevents.ApprovalRequestedPayload{
				TaskID:      task.ID,
				RunID:       &run.ID,
				Status:      approval.Status,
				RequestedBy: params.RequestedBy,
			},
			OccurredAt: now,
		})
	})

	return task, run, approval, err
}

func (store *Store) ResolveApproval(ctx context.Context, params ResolveApprovalParams) (Approval, error) {
	now := store.now()
	var approval Approval

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		current, task, err := store.getApprovalWithTaskTx(ctx, tx, params.ApprovalID)
		if err != nil {
			return err
		}

		if current.Status != "pending" {
			return fmt.Errorf("approval %d is already %s", current.ID, current.Status)
		}

		if params.Status == "approved" {
			runIDs := make([]int64, 0, 2)
			if current.RunID != nil {
				runIDs = append(runIDs, *current.RunID)
			}
			if task.CurrentRunID != nil && (current.RunID == nil || *task.CurrentRunID != *current.RunID) {
				runIDs = append(runIDs, *task.CurrentRunID)
			}
			for _, runID := range runIDs {
				linkedRun, _, err := store.getRunWithTaskTx(ctx, tx, runID)
				if err != nil {
					return err
				}
				if linkedRun.Status == "running" {
					var activeApprovalWaitPackets int
					row := tx.QueryRowContext(ctx, `
						SELECT COUNT(*)
						FROM context_packets
						WHERE task_id = ? AND run_id = ? AND packet_kind = 'wake' AND trigger = 'approval_wait' AND status = 'active'
					`, task.ID, linkedRun.ID)
					if err := row.Scan(&activeApprovalWaitPackets); err != nil {
						return err
					}
					if activeApprovalWaitPackets == 0 {
						return fmt.Errorf("approval %d cannot be approved while run %d is still running", current.ID, linkedRun.ID)
					}
				}
			}
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE approvals
			SET status = ?, resolved_at = ?, decision_by = ?, reason = ?
			WHERE id = ?
		`,
			params.Status,
			formatTime(now),
			params.DecisionBy,
			params.Reason,
			params.ApprovalID,
		); err != nil {
			return err
		}

		current.Status = params.Status
		current.ResolvedAt = &now
		current.DecisionBy = params.DecisionBy
		current.Reason = params.Reason
		approval = current

		projectID := task.ProjectID
		if err := appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamApproval,
			StreamID:   approval.ID,
			EventType:  runtimeevents.EventApprovalResolved,
			Scope:      task.Scope,
			ProjectID:  &projectID,
			TaskID:     &task.ID,
			RunID:      approval.RunID,
			Payload: runtimeevents.ApprovalResolvedPayload{
				Status:     approval.Status,
				DecisionBy: approval.DecisionBy,
				Reason:     approval.Reason,
			},
			OccurredAt: now,
		}); err != nil {
			return err
		}

		if params.Status == "approved" && task.Status == "blocked" {
			row := tx.QueryRowContext(ctx, `
				SELECT COUNT(*)
				FROM approvals
				WHERE task_id = ? AND status = 'pending'
			`, task.ID)
			var pendingApprovals int
			if err := row.Scan(&pendingApprovals); err != nil {
				return err
			}
			if pendingApprovals > 0 {
				return nil
			}

			previousTask := task
			var browserMutationApprovals int
			row = tx.QueryRowContext(ctx, `
				SELECT COUNT(*)
				FROM browser_mutation_requests
				WHERE approval_id = ?
			`, current.ID)
			if err := row.Scan(&browserMutationApprovals); err != nil {
				return err
			}
			if browserMutationApprovals > 0 {
				if _, err := tx.ExecContext(ctx, `
					UPDATE tasks
					SET status = ?, current_run_id = NULL, blocked_reason = ?, updated_at = ?
					WHERE id = ?
				`, "blocked", "approval_resolved_waiting_for_browser_continuation", formatTime(now), task.ID); err != nil {
					return err
				}
				task.Status = "blocked"
				task.CurrentRunID = nil
				task.BlockedReason = "approval_resolved_waiting_for_browser_continuation"
				task.UpdatedAt = now
				return appendTaskStatusChangedEventTx(ctx, tx, previousTask, task, nil, now)
			}
			if _, err := tx.ExecContext(ctx, `
				UPDATE tasks
				SET status = ?, current_run_id = NULL, blocked_reason = '', updated_at = ?
				WHERE id = ?
			`, "queued", formatTime(now), task.ID); err != nil {
				return err
			}

			if err := supersedeActiveTaskWakePacketsTx(ctx, tx, task.ID); err != nil {
				return err
			}

			task.Status = "queued"
			task.CurrentRunID = nil
			task.BlockedReason = ""
			task.UpdatedAt = now

			return appendTaskStatusChangedEventTx(ctx, tx, previousTask, task, nil, now)
		}

		return nil
	})

	return approval, err
}

func (store *Store) CurrentApprovalSnapshotHashes(ctx context.Context, approvalID int64) (string, string, error) {
	var policySnapshotHash string
	var runtimeSnapshotHash string
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		approval, task, err := store.getApprovalWithTaskTx(ctx, tx, approvalID)
		if err != nil {
			return err
		}
		policySnapshotHash, runtimeSnapshotHash, err = store.approvalSnapshotHashesTx(ctx, tx, task, approval.RunID)
		return err
	})
	return policySnapshotHash, runtimeSnapshotHash, err
}

func (store *Store) approvalSnapshotHashesTx(ctx context.Context, tx *sql.Tx, task Task, runID *int64) (string, string, error) {
	project, err := store.getProjectTx(ctx, tx, task.ProjectID)
	if err != nil {
		return "", "", err
	}
	policySnapshotHash, err := approvalPolicySnapshotHash(project, task)
	if err != nil {
		return "", "", err
	}
	var run *Run
	if runID != nil {
		loaded, err := store.getRunTx(ctx, tx, *runID)
		if err != nil {
			return "", "", err
		}
		run = &loaded
	}
	runtimeSnapshotHash, err := approvalRuntimeSnapshotHash(task, run)
	if err != nil {
		return "", "", err
	}
	return policySnapshotHash, runtimeSnapshotHash, nil
}

func approvalPolicySnapshotHash(project Project, task Task) (string, error) {
	return stableApprovalHash(struct {
		Version               int    `json:"version"`
		ProjectKey            string `json:"project_key"`
		ProjectScope          string `json:"project_scope"`
		GitRoot               string `json:"git_root"`
		DefaultBranch         string `json:"default_branch"`
		GitHubRepo            string `json:"github_repo"`
		ManifestPath          string `json:"manifest_path"`
		TaskScope             string `json:"task_scope"`
		ActionKey             string `json:"action_key"`
		WorkKind              string `json:"work_kind"`
		ExecutionIntent       string `json:"execution_intent"`
		ExecutionIntentSource string `json:"execution_intent_source"`
	}{
		Version:               1,
		ProjectKey:            project.Key,
		ProjectScope:          project.Scope,
		GitRoot:               project.GitRoot,
		DefaultBranch:         project.DefaultBranch,
		GitHubRepo:            project.GitHubRepo,
		ManifestPath:          project.ManifestPath,
		TaskScope:             task.Scope,
		ActionKey:             task.ActionKey,
		WorkKind:              task.WorkKind,
		ExecutionIntent:       task.ExecutionIntent,
		ExecutionIntentSource: task.ExecutionIntentSource,
	})
}

func approvalRuntimeSnapshotHash(task Task, run *Run) (string, error) {
	type runSnapshot struct {
		ID             int64  `json:"id"`
		Status         string `json:"status"`
		Attempt        int    `json:"attempt"`
		Executor       string `json:"executor"`
		TerminalReason string `json:"terminal_reason"`
		ArtifactsJSON  string `json:"artifacts_json"`
	}
	payload := struct {
		Version      int          `json:"version"`
		TaskID       int64        `json:"task_id"`
		TaskKey      string       `json:"task_key"`
		CurrentRunID *int64       `json:"current_run_id,omitempty"`
		Run          *runSnapshot `json:"run,omitempty"`
	}{
		Version:      1,
		TaskID:       task.ID,
		TaskKey:      task.Key,
		CurrentRunID: task.CurrentRunID,
	}
	if run != nil {
		payload.Run = &runSnapshot{
			ID:             run.ID,
			Status:         run.Status,
			Attempt:        run.Attempt,
			Executor:       run.Executor,
			TerminalReason: run.TerminalReason,
			ArtifactsJSON:  normalizeArtifactsJSON(run.ArtifactsJSON),
		}
	}
	return stableApprovalHash(payload)
}

func stableApprovalHash(payload any) (string, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func (store *Store) ResolveStalledRun(ctx context.Context, params ResolveStalledRunParams) error {
	now := store.now()
	artifactsJSON := normalizeArtifactsJSON(params.ArtifactsJSON)
	terminalReason := strings.TrimSpace(params.TerminalReason)

	return store.withTx(ctx, func(tx *sql.Tx) error {
		currentRun, currentTask, err := store.getRunWithTaskTx(ctx, tx, params.RunID)
		if err != nil {
			return err
		}
		if currentRun.TaskID != params.TaskID {
			return sql.ErrNoRows
		}
		if (currentRun.Status != "running" && currentRun.Status != "executing") || currentTask.CurrentRunID == nil || *currentTask.CurrentRunID != currentRun.ID {
			return sql.ErrNoRows
		}

		row := tx.QueryRowContext(ctx, `
			SELECT
				id,
				project_id,
				task_id,
				run_id,
				mode,
				branch_name,
				worktree_path,
				repo_root,
				state,
				heartbeat_at,
				released_at,
				cleaned_up_at,
				created_at,
				updated_at
			FROM worktree_leases
			WHERE task_id = ?
			  AND run_id = ?
			  AND state = 'active'
			ORDER BY id DESC
			LIMIT 1
		`, currentTask.ID, currentRun.ID)
		lease, err := scanWorktreeLease(row)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil {
			if _, err := tx.ExecContext(ctx, `
				UPDATE worktree_leases
				SET state = ?, released_at = ?, updated_at = ?
				WHERE id = ?
			`, "released", formatTime(now), formatTime(now), lease.ID); err != nil {
				return err
			}
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE runs
			SET status = ?, finished_at = ?, summary = ?, terminal_reason = ?, artifacts_json = ?
			WHERE id = ?
		`, "interrupted", formatTime(now), params.Summary, terminalReason, artifactsJSON, currentRun.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE tasks
			SET status = ?, current_run_id = NULL, summary = ?, terminal_reason = ?, artifacts_json = ?, updated_at = ?
			WHERE id = ?
		`, params.TaskStatus, params.Summary, terminalReason, artifactsJSON, formatTime(now), currentTask.ID); err != nil {
			return err
		}

		projectID := currentTask.ProjectID
		if err := appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamRun,
			StreamID:   currentRun.ID,
			EventType:  runtimeevents.EventRunFinished,
			Scope:      currentTask.Scope,
			ProjectID:  &projectID,
			TaskID:     &currentTask.ID,
			RunID:      &currentRun.ID,
			Payload: runtimeevents.RunFinishedPayload{
				Status:         "interrupted",
				Summary:        params.Summary,
				TerminalReason: terminalReason,
				ArtifactsJSON:  artifactsJSON,
			},
			OccurredAt: now,
		}); err != nil {
			return err
		}

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamTask,
			StreamID:   currentTask.ID,
			EventType:  runtimeevents.EventTaskStatusChanged,
			Scope:      currentTask.Scope,
			ProjectID:  &projectID,
			TaskID:     &currentTask.ID,
			Payload: runtimeevents.TaskStatusChangedPayload{
				PreviousStatus: currentTask.Status,
				Status:         params.TaskStatus,
				Summary:        params.Summary,
				TerminalReason: terminalReason,
				ArtifactsJSON:  artifactsJSON,
			},
			OccurredAt: now,
		})
	})
}

func (store *Store) OpenIncident(ctx context.Context, params OpenIncidentParams) (Incident, error) {
	now := store.now()
	var incident Incident

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		contextRow, err := store.runContextTx(ctx, tx, params.RunID)
		if err != nil {
			return err
		}

		result, err := tx.ExecContext(ctx, `
			INSERT INTO incidents (run_id, severity, status, summary, details_json, opened_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)
		`,
			nullInt64(params.RunID),
			params.Severity,
			params.Status,
			params.Summary,
			params.DetailsJSON,
			formatTime(now),
			formatTime(now),
		)
		if err != nil {
			return err
		}

		incidentID, err := result.LastInsertId()
		if err != nil {
			return err
		}

		incident = Incident{
			ID:          incidentID,
			RunID:       params.RunID,
			Severity:    params.Severity,
			Status:      params.Status,
			Summary:     params.Summary,
			DetailsJSON: params.DetailsJSON,
			OpenedAt:    now,
			UpdatedAt:   now,
		}

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamIncident,
			StreamID:   incident.ID,
			EventType:  runtimeevents.EventIncidentOpened,
			Scope:      contextRow.Scope,
			ProjectID:  contextRow.ProjectID,
			TaskID:     contextRow.TaskID,
			RunID:      params.RunID,
			Payload: runtimeevents.IncidentOpenedPayload{
				Severity: incident.Severity,
				Status:   incident.Status,
				Summary:  incident.Summary,
			},
			OccurredAt: now,
		})
	})

	return incident, err
}

func (store *Store) UpdateIncidentStatus(ctx context.Context, params UpdateIncidentStatusParams) (Incident, error) {
	now := store.now()
	var incident Incident

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		current, contextRow, err := store.getIncidentTx(ctx, tx, params.IncidentID)
		if err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE incidents
			SET status = ?, details_json = ?, updated_at = ?
			WHERE id = ?
		`, params.Status, params.DetailsJSON, formatTime(now), params.IncidentID); err != nil {
			return err
		}

		previousStatus := current.Status
		current.Status = params.Status
		current.DetailsJSON = params.DetailsJSON
		current.UpdatedAt = now
		incident = current

		eventType, payload, ok := incidentStatusEvent(previousStatus, params.Status, params.Reason)
		if !ok {
			return nil
		}

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamIncident,
			StreamID:   incident.ID,
			EventType:  eventType,
			Scope:      contextRow.Scope,
			ProjectID:  contextRow.ProjectID,
			TaskID:     contextRow.TaskID,
			RunID:      incident.RunID,
			Payload:    payload,
			OccurredAt: now,
		})
	})

	return incident, err
}

func (store *Store) StartRecovery(ctx context.Context, params StartRecoveryParams) (Recovery, error) {
	now := store.now()
	var recovery Recovery

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		contextRow, err := store.recoveryContextTx(ctx, tx, params.IncidentID, params.RunID)
		if err != nil {
			return err
		}

		result, err := tx.ExecContext(ctx, `
			INSERT INTO recoveries (incident_id, run_id, status, strategy, details_json, started_at, finished_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, NULL, ?)
		`,
			nullInt64(params.IncidentID),
			nullInt64(params.RunID),
			params.Status,
			params.Strategy,
			params.DetailsJSON,
			formatTime(now),
			formatTime(now),
		)
		if err != nil {
			return err
		}

		recoveryID, err := result.LastInsertId()
		if err != nil {
			return err
		}

		recovery = Recovery{
			ID:          recoveryID,
			IncidentID:  params.IncidentID,
			RunID:       params.RunID,
			Status:      params.Status,
			Strategy:    params.Strategy,
			DetailsJSON: params.DetailsJSON,
			StartedAt:   now,
			UpdatedAt:   now,
		}

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamRecovery,
			StreamID:   recovery.ID,
			EventType:  runtimeevents.EventRecoveryStarted,
			Scope:      contextRow.Scope,
			ProjectID:  contextRow.ProjectID,
			TaskID:     contextRow.TaskID,
			RunID:      params.RunID,
			Payload: runtimeevents.RecoveryStartedPayload{
				Status:   recovery.Status,
				Strategy: recovery.Strategy,
			},
			OccurredAt: now,
		})
	})

	return recovery, err
}

func (store *Store) RecordRecoveryAction(ctx context.Context, params RecordRecoveryActionParams) error {
	now := store.now()

	return store.withTx(ctx, func(tx *sql.Tx) error {
		recovery, contextRow, err := store.getRecoveryTx(ctx, tx, params.RecoveryID)
		if err != nil {
			return err
		}

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamRecovery,
			StreamID:   recovery.ID,
			EventType:  runtimeevents.EventRecoveryActionExecuted,
			Scope:      contextRow.Scope,
			ProjectID:  contextRow.ProjectID,
			TaskID:     contextRow.TaskID,
			RunID:      recovery.RunID,
			Payload: runtimeevents.RecoveryActionExecutedPayload{
				Playbook:          params.Playbook,
				FaultKey:          params.FaultKey,
				ActionName:        params.ActionName,
				Attempt:           params.Attempt,
				Result:            params.Result,
				Description:       params.Description,
				ContractViolation: params.ContractViolation,
			},
			OccurredAt: now,
		})
	})
}

func (store *Store) CompleteRecovery(ctx context.Context, params CompleteRecoveryParams) (Recovery, error) {
	now := store.now()
	var recovery Recovery

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		current, contextRow, err := store.getRecoveryTx(ctx, tx, params.RecoveryID)
		if err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE recoveries
			SET status = ?, details_json = ?, finished_at = ?, updated_at = ?
			WHERE id = ?
		`,
			params.Status,
			params.DetailsJSON,
			formatTime(now),
			formatTime(now),
			params.RecoveryID,
		); err != nil {
			return err
		}

		current.Status = params.Status
		current.DetailsJSON = params.DetailsJSON
		current.FinishedAt = &now
		current.UpdatedAt = now
		recovery = current

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamRecovery,
			StreamID:   recovery.ID,
			EventType:  runtimeevents.EventRecoveryCompleted,
			Scope:      contextRow.Scope,
			ProjectID:  contextRow.ProjectID,
			TaskID:     contextRow.TaskID,
			RunID:      recovery.RunID,
			Payload: runtimeevents.RecoveryCompletedPayload{
				Status: recovery.Status,
			},
			OccurredAt: now,
		})
	})

	return recovery, err
}

func (store *Store) RecordRegistryVersion(ctx context.Context, params RecordRegistryVersionParams) (RegistryVersion, error) {
	now := store.now()
	var version RegistryVersion

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			INSERT INTO registry_versions (source, version_hash, compiled_at, notes)
			VALUES (?, ?, ?, ?)
		`,
			params.Source,
			params.VersionHash,
			formatTime(now),
			nullIfEmpty(params.Notes),
		)
		if err != nil {
			return err
		}

		versionID, err := result.LastInsertId()
		if err != nil {
			return err
		}

		version = RegistryVersion{
			ID:          versionID,
			Source:      params.Source,
			VersionHash: params.VersionHash,
			CompiledAt:  now,
			Notes:       params.Notes,
		}

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamRegistryVersion,
			StreamID:   version.ID,
			EventType:  runtimeevents.EventRegistryVersionRecorded,
			Scope:      "global",
			Payload: runtimeevents.RegistryVersionRecordedPayload{
				Source:      version.Source,
				VersionHash: version.VersionHash,
				Notes:       version.Notes,
			},
			OccurredAt: now,
		})
	})

	return version, err
}

func (store *Store) RecordExecutorHealth(ctx context.Context, params RecordExecutorHealthParams) (ExecutorHealth, error) {
	now := store.now()
	var health ExecutorHealth

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			INSERT INTO executor_health (executor, status, checked_at, latency_ms, details_json)
			VALUES (?, ?, ?, ?, ?)
		`,
			params.Executor,
			params.Status,
			formatTime(now),
			params.LatencyMS,
			params.DetailsJSON,
		)
		if err != nil {
			return err
		}

		healthID, err := result.LastInsertId()
		if err != nil {
			return err
		}

		health = ExecutorHealth{
			ID:          healthID,
			Executor:    params.Executor,
			Status:      params.Status,
			CheckedAt:   now,
			LatencyMS:   params.LatencyMS,
			DetailsJSON: params.DetailsJSON,
		}

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamExecutorHealth,
			StreamID:   health.ID,
			EventType:  runtimeevents.EventExecutorHealthRecorded,
			Scope:      "global",
			Payload: runtimeevents.ExecutorHealthRecordedPayload{
				Executor:  health.Executor,
				Status:    health.Status,
				LatencyMS: health.LatencyMS,
			},
			OccurredAt: now,
		})
	})

	return health, err
}

func (store *Store) LatestExecutorHealth(ctx context.Context, executor string) (ExecutorHealth, error) {
	var health ExecutorHealth
	var checkedAtStr string
	row := store.db.QueryRowContext(ctx, `
		SELECT id, executor, status, checked_at, latency_ms, details_json
		FROM executor_health
		WHERE executor = ?
		ORDER BY checked_at DESC
		LIMIT 1
	`, executor)
	err := row.Scan(
		&health.ID,
		&health.Executor,
		&health.Status,
		&checkedAtStr,
		&health.LatencyMS,
		&health.DetailsJSON,
	)
	if err == sql.ErrNoRows {
		return ExecutorHealth{}, nil
	}
	if err != nil {
		return ExecutorHealth{}, err
	}
	if checkedAtStr != "" {
		checkedAt, err := time.Parse(time.RFC3339Nano, checkedAtStr)
		if err != nil {
			checkedAt, err = time.Parse("2006-01-02T15:04:05.000000000Z", checkedAtStr)
		}
		if err != nil {
			return ExecutorHealth{}, fmt.Errorf("parse checked_at %q: %w", checkedAtStr, err)
		}
		health.CheckedAt = checkedAt
	}
	return health, nil
}

func (store *Store) RecordSkillLifecycleEvent(ctx context.Context, params RecordSkillLifecycleEventParams) error {
	now := store.now()
	scope := strings.TrimSpace(params.Scope)
	if scope == "" {
		scope = "repo"
	}

	return store.withTx(ctx, func(tx *sql.Tx) error {
		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamSkill,
			StreamID:   skillEventStreamID(params.SkillKey),
			EventType:  runtimeevents.EventSkillLifecycleRecorded,
			Scope:      scope,
			ProjectID:  params.ProjectID,
			Payload: runtimeevents.SkillLifecycleRecordedPayload{
				SkillKey:         params.SkillKey,
				Operation:        params.Operation,
				Outcome:          params.Outcome,
				ExecutionProfile: params.ExecutionProfile,
				RuntimeEffect:    params.RuntimeEffect,
				Version:          params.Version,
				HandlerType:      params.HandlerType,
				HandlerRef:       params.HandlerRef,
				Permissions:      append([]string(nil), params.Permissions...),
				DurationMS:       params.DurationMS,
				ErrorCode:        params.ErrorCode,
				ErrorText:        params.ErrorText,
			},
			OccurredAt: now,
		})
	})
}

func (store *Store) RecordDesignRequestCreatedEvent(ctx context.Context, params RecordDesignRequestCreatedEventParams) error {
	now := store.now()
	scope := strings.TrimSpace(params.Scope)
	if scope == "" {
		scope = "repo"
	}

	return store.withTx(ctx, func(tx *sql.Tx) error {
		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamSkill,
			StreamID:   skillEventStreamID(params.SkillKey),
			EventType:  runtimeevents.EventDesignRequestCreated,
			Scope:      scope,
			ProjectID:  params.ProjectID,
			Payload: runtimeevents.DesignRequestCreatedPayload{
				RequestArtifactID: params.RequestArtifactID,
				SkillKey:          params.SkillKey,
				Scope:             params.Scope,
				Status:            params.Status,
				ArtifactType:      params.ArtifactType,
				Summary:           params.Summary,
				ExecutionProfile:  params.ExecutionProfile,
			},
			OccurredAt: now,
		})
	})
}

func (store *Store) RecordDesignExecutionStartedEvent(ctx context.Context, params RecordDesignExecutionStartedEventParams) error {
	now := store.now()
	scope := strings.TrimSpace(params.Scope)
	if scope == "" {
		scope = "repo"
	}

	return store.withTx(ctx, func(tx *sql.Tx) error {
		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamSkill,
			StreamID:   skillEventStreamID(params.SkillKey),
			EventType:  runtimeevents.EventDesignExecutionStarted,
			Scope:      scope,
			ProjectID:  params.ProjectID,
			Payload: runtimeevents.DesignExecutionStartedPayload{
				RequestArtifactID: params.RequestArtifactID,
				SkillKey:          params.SkillKey,
				Scope:             params.Scope,
				ToolKey:           params.ToolKey,
				Summary:           params.Summary,
				ExecutionProfile:  params.ExecutionProfile,
			},
			OccurredAt: now,
		})
	})
}

func (store *Store) RecordDesignArtifactCreatedEvent(ctx context.Context, params RecordDesignArtifactCreatedEventParams) error {
	now := store.now()
	scope := strings.TrimSpace(params.Scope)
	if scope == "" {
		scope = "repo"
	}

	return store.withTx(ctx, func(tx *sql.Tx) error {
		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamSkill,
			StreamID:   skillEventStreamID(params.SkillKey),
			EventType:  runtimeevents.EventDesignArtifactCreated,
			Scope:      scope,
			ProjectID:  params.ProjectID,
			Payload: runtimeevents.DesignArtifactCreatedPayload{
				RequestArtifactID: params.RequestArtifactID,
				OutputArtifactID:  params.OutputArtifactID,
				SkillKey:          params.SkillKey,
				Scope:             params.Scope,
				ArtifactType:      params.ArtifactType,
				Status:            params.Status,
				Summary:           params.Summary,
			},
			OccurredAt: now,
		})
	})
}

func (store *Store) CreateSkillArtifact(ctx context.Context, params CreateSkillArtifactParams) (SkillArtifact, error) {
	now := store.now()
	params = normalizeCreateSkillArtifactParams(params)

	if !json.Valid([]byte(params.OutputJSON)) {
		return SkillArtifact{}, fmt.Errorf("invalid skill artifact output JSON")
	}
	if !json.Valid([]byte(params.PermissionsJSON)) {
		return SkillArtifact{}, fmt.Errorf("invalid skill artifact permissions JSON")
	}

	var artifact SkillArtifact
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			INSERT INTO skill_artifacts (
				skill_key,
				scope,
				project_id,
				status,
				artifact_type,
				summary,
				output_json,
				raw_output,
				handler_ref,
				execution_profile,
				permissions_json,
				created_at,
				updated_at
			)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			params.SkillKey,
			params.Scope,
			nullInt64(params.ProjectID),
			params.Status,
			params.ArtifactType,
			params.Summary,
			params.OutputJSON,
			params.RawOutput,
			params.HandlerRef,
			params.ExecutionProfile,
			params.PermissionsJSON,
			formatTime(now),
			formatTime(now),
		)
		if err != nil {
			return err
		}

		artifactID, err := result.LastInsertId()
		if err != nil {
			return err
		}
		record, err := scanSkillArtifact(tx.QueryRowContext(ctx, `
			SELECT id, skill_key, scope, project_id, status, artifact_type, summary, output_json, raw_output, handler_ref, execution_profile, permissions_json, review_decision, reviewed_at, reviewed_by, review_reason, follow_on_task_id, follow_on_task_key, created_at, updated_at
			FROM skill_artifacts
			WHERE id = ?
		`, artifactID))
		if err != nil {
			return err
		}
		artifact = record

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamSkill,
			StreamID:   skillEventStreamID(params.SkillKey),
			EventType:  runtimeevents.EventSkillArtifactRecorded,
			Scope:      params.Scope,
			ProjectID:  params.ProjectID,
			Payload: runtimeevents.SkillArtifactRecordedPayload{
				ArtifactID:       artifact.ID,
				SkillKey:         artifact.SkillKey,
				Status:           artifact.Status,
				ArtifactType:     artifact.ArtifactType,
				Summary:          artifact.Summary,
				ExecutionProfile: artifact.ExecutionProfile,
				RuntimeEffect:    "durable_reviewable_artifact",
				HandlerRef:       artifact.HandlerRef,
				Permissions:      decodeStringList(artifact.PermissionsJSON),
			},
			OccurredAt: now,
		})
	})
	return artifact, err
}

func (store *Store) ListSkillArtifacts(ctx context.Context, params ListSkillArtifactsParams) ([]SkillArtifact, error) {
	query := `
		SELECT id, skill_key, scope, project_id, status, artifact_type, summary, output_json, raw_output, handler_ref, execution_profile, permissions_json, review_decision, reviewed_at, reviewed_by, review_reason, follow_on_task_id, follow_on_task_key, created_at, updated_at
		FROM skill_artifacts
		WHERE 1=1
	`
	args := []any{}
	if params.SkillKey != "" {
		query += ` AND skill_key = ?`
		args = append(args, params.SkillKey)
	}
	if params.Status != "" {
		query += ` AND status = ?`
		args = append(args, params.Status)
	}
	query += ` ORDER BY id ASC`
	if params.Limit > 0 {
		query += ` LIMIT ?`
		args = append(args, params.Limit)
	}

	rows, err := store.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var artifacts []SkillArtifact
	for rows.Next() {
		artifact, err := scanSkillArtifact(rows)
		if err != nil {
			return nil, err
		}
		artifacts = append(artifacts, artifact)
	}
	return artifacts, rows.Err()
}

func (store *Store) GetSkillArtifact(ctx context.Context, artifactID int64) (SkillArtifact, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT id, skill_key, scope, project_id, status, artifact_type, summary, output_json, raw_output, handler_ref, execution_profile, permissions_json, review_decision, reviewed_at, reviewed_by, review_reason, follow_on_task_id, follow_on_task_key, created_at, updated_at
		FROM skill_artifacts
		WHERE id = ?
	`, artifactID)
	return scanSkillArtifact(row)
}

func (store *Store) ReviewSkillArtifact(ctx context.Context, params ReviewSkillArtifactParams) (SkillArtifact, error) {
	now := store.now()
	reviewedBy := strings.TrimSpace(params.ReviewedBy)
	if reviewedBy == "" {
		reviewedBy = "operator"
	}
	var artifact SkillArtifact
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		current, err := scanSkillArtifact(tx.QueryRowContext(ctx, `
			SELECT id, skill_key, scope, project_id, status, artifact_type, summary, output_json, raw_output, handler_ref, execution_profile, permissions_json, review_decision, reviewed_at, reviewed_by, review_reason, follow_on_task_id, follow_on_task_key, created_at, updated_at
			FROM skill_artifacts
			WHERE id = ?
		`, params.ArtifactID))
		if err != nil {
			return err
		}
		previousStatus := current.Status

		if _, err := tx.ExecContext(ctx, `
			UPDATE skill_artifacts
			SET status = ?,
			    review_decision = ?,
			    reviewed_at = ?,
			    reviewed_by = ?,
			    review_reason = ?,
			    follow_on_task_id = ?,
			    follow_on_task_key = ?,
			    updated_at = ?
			WHERE id = ?
		`,
			params.Status,
			params.Decision,
			formatTime(now),
			reviewedBy,
			params.Reason,
			nullInt64(params.FollowOnTaskID),
			params.FollowOnTaskKey,
			formatTime(now),
			params.ArtifactID,
		); err != nil {
			return err
		}

		updated, err := scanSkillArtifact(tx.QueryRowContext(ctx, `
			SELECT id, skill_key, scope, project_id, status, artifact_type, summary, output_json, raw_output, handler_ref, execution_profile, permissions_json, review_decision, reviewed_at, reviewed_by, review_reason, follow_on_task_id, follow_on_task_key, created_at, updated_at
			FROM skill_artifacts
			WHERE id = ?
		`, params.ArtifactID))
		if err != nil {
			return err
		}
		artifact = updated

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamSkill,
			StreamID:   skillEventStreamID(updated.SkillKey),
			EventType:  runtimeevents.EventSkillArtifactReviewed,
			Scope:      updated.Scope,
			ProjectID:  updated.ProjectID,
			TaskID:     params.FollowOnTaskID,
			Payload: runtimeevents.SkillArtifactReviewedPayload{
				ArtifactID:        updated.ID,
				SkillKey:          updated.SkillKey,
				Decision:          params.Decision,
				Status:            updated.Status,
				PreviousStatus:    previousStatus,
				ReviewedBy:        reviewedBy,
				Reason:            params.Reason,
				Repeated:          params.Repeated,
				WorkCreated:       params.WorkCreated,
				FollowOnTaskID:    params.FollowOnTaskID,
				FollowOnTaskKey:   params.FollowOnTaskKey,
				FollowOnTaskState: params.FollowOnTaskState,
			},
			OccurredAt: now,
		})
	})
	return artifact, err
}

func (store *Store) CreateContextPacket(ctx context.Context, params CreateContextPacketParams) (ContextPacket, error) {
	now := store.now()
	var packet ContextPacket
	params = normalizeCreateContextPacketParams(params)

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		contextRow, err := store.contextPacketContextTx(ctx, tx, params.TaskID, params.RunID)
		if err != nil {
			return err
		}

		if params.SupersedesPacketID != nil {
			supersededPacket, err := store.getContextPacketTx(ctx, tx, *params.SupersedesPacketID)
			if err != nil {
				return err
			}
			if supersededPacket.Status == "active" {
				if _, err := tx.ExecContext(ctx, `
					UPDATE context_packets
					SET status = ?
					WHERE id = ?
				`, "superseded", supersededPacket.ID); err != nil {
					return err
				}
			}
		}

		result, err := tx.ExecContext(ctx, `
			INSERT INTO context_packets (
				task_id,
				run_id,
				packet_kind,
				packet_scope,
				trigger,
				checkpoint_key,
				supersedes_packet_id,
				status,
				summary,
				payload_json,
				created_at
			)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			nullInt64(params.TaskID),
			nullInt64(params.RunID),
			params.PacketKind,
			params.PacketScope,
			params.Trigger,
			params.CheckpointKey,
			nullInt64(params.SupersedesPacketID),
			params.Status,
			params.Summary,
			params.PayloadJSON,
			formatTime(now),
		)
		if err != nil {
			return err
		}

		packetID, err := result.LastInsertId()
		if err != nil {
			return err
		}

		packet = ContextPacket{
			ID:                 packetID,
			TaskID:             params.TaskID,
			RunID:              params.RunID,
			PacketKind:         params.PacketKind,
			PacketScope:        params.PacketScope,
			Trigger:            params.Trigger,
			CheckpointKey:      params.CheckpointKey,
			SupersedesPacketID: params.SupersedesPacketID,
			Status:             params.Status,
			Summary:            params.Summary,
			PayloadJSON:        params.PayloadJSON,
			CreatedAt:          now,
		}

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamContextPacket,
			StreamID:   packet.ID,
			EventType:  runtimeevents.EventContextPacketCreated,
			Scope:      contextRow.Scope,
			ProjectID:  contextRow.ProjectID,
			TaskID:     params.TaskID,
			RunID:      params.RunID,
			Payload: runtimeevents.ContextPacketCreatedPayload{
				PacketKind:  packet.PacketKind,
				PacketScope: packet.PacketScope,
				Trigger:     packet.Trigger,
				Status:      packet.Status,
				Summary:     packet.Summary,
			},
			OccurredAt: now,
		})
	})

	return packet, err
}

func (store *Store) RecordConversationTranscript(ctx context.Context, params RecordConversationTranscriptParams) (ConversationTranscript, error) {
	now := store.now()
	var transcript ConversationTranscript

	params.Scope = strings.TrimSpace(params.Scope)
	params.ScopeKey = strings.TrimSpace(params.ScopeKey)
	params.Mode = strings.TrimSpace(params.Mode)
	if params.Scope == "" {
		return ConversationTranscript{}, fmt.Errorf("conversation transcript scope is required")
	}
	if params.ScopeKey == "" {
		return ConversationTranscript{}, fmt.Errorf("conversation transcript scope key is required")
	}
	if params.Mode == "" {
		params.Mode = "ask"
	}

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		if _, _, _, err := store.validateProjectTaskRunLineageTx(ctx, tx, params.ProjectID, params.TaskID, params.RunID, params.Scope, params.ScopeKey, "conversation transcript"); err != nil {
			return err
		}

		result, err := tx.ExecContext(ctx, `
			INSERT INTO conversation_transcripts (
				project_id,
				task_id,
				run_id,
				scope,
				scope_key,
				mode,
				prompt,
				response,
				tool_summary,
				executor,
				created_at
			)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			nullInt64(params.ProjectID),
			nullInt64(params.TaskID),
			nullInt64(params.RunID),
			params.Scope,
			params.ScopeKey,
			params.Mode,
			params.Prompt,
			params.Response,
			params.ToolSummary,
			params.Executor,
			formatTime(now),
		)
		if err != nil {
			return err
		}

		transcriptID, err := result.LastInsertId()
		if err != nil {
			return err
		}

		transcript = ConversationTranscript{
			ID:          transcriptID,
			ProjectID:   params.ProjectID,
			TaskID:      params.TaskID,
			RunID:       params.RunID,
			Scope:       params.Scope,
			ScopeKey:    params.ScopeKey,
			Mode:        params.Mode,
			Prompt:      params.Prompt,
			Response:    params.Response,
			ToolSummary: params.ToolSummary,
			Executor:    params.Executor,
			CreatedAt:   now,
		}

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamConversation,
			StreamID:   transcript.ID,
			EventType:  runtimeevents.EventConversationTranscriptRecorded,
			Scope:      transcript.Scope,
			ProjectID:  transcript.ProjectID,
			TaskID:     transcript.TaskID,
			RunID:      transcript.RunID,
			Payload: runtimeevents.ConversationTranscriptRecordedPayload{
				Scope:    transcript.Scope,
				ScopeKey: transcript.ScopeKey,
				Mode:     transcript.Mode,
				Executor: transcript.Executor,
				TaskID:   transcript.TaskID,
				RunID:    transcript.RunID,
			},
			OccurredAt: now,
		})
	})

	return transcript, err
}

func (store *Store) ListConversationTranscripts(ctx context.Context, params ListConversationTranscriptsParams) ([]ConversationTranscript, error) {
	query := `
		SELECT
			id,
			project_id,
			task_id,
			run_id,
			scope,
			scope_key,
			mode,
			prompt,
			response,
			tool_summary,
			executor,
			created_at
		FROM conversation_transcripts
		WHERE 1 = 1
	`
	var args []any
	if params.ProjectID != nil {
		query += ` AND project_id = ?`
		args = append(args, *params.ProjectID)
	}
	if params.TaskID != nil {
		query += ` AND task_id = ?`
		args = append(args, *params.TaskID)
	}
	if params.RunID != nil {
		query += ` AND run_id = ?`
		args = append(args, *params.RunID)
	}
	if params.Scope != "" {
		query += ` AND scope = ?`
		args = append(args, params.Scope)
	}
	if params.ScopeKey != "" {
		query += ` AND scope_key = ?`
		args = append(args, params.ScopeKey)
	}
	if params.Mode != "" {
		query += ` AND mode = ?`
		args = append(args, params.Mode)
	}
	query += ` ORDER BY id ASC`

	rows, err := store.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var transcripts []ConversationTranscript
	for rows.Next() {
		transcript, err := scanConversationTranscript(rows)
		if err != nil {
			return nil, err
		}
		transcripts = append(transcripts, transcript)
	}

	return transcripts, rows.Err()
}

func (store *Store) RecordMemorySummary(ctx context.Context, params RecordMemorySummaryParams) (MemorySummary, error) {
	now := store.now()
	var summary MemorySummary

	params.Scope = strings.TrimSpace(params.Scope)
	params.ScopeKey = strings.TrimSpace(params.ScopeKey)
	params.MemoryType = strings.TrimSpace(params.MemoryType)
	if params.Scope == "" {
		return MemorySummary{}, fmt.Errorf("memory summary scope is required")
	}
	if params.ScopeKey == "" {
		return MemorySummary{}, fmt.Errorf("memory summary scope key is required")
	}
	if params.MemoryType == "" {
		return MemorySummary{}, fmt.Errorf("memory summary type is required")
	}

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		if _, _, _, err := store.validateProjectTaskRunLineageTx(ctx, tx, params.ProjectID, params.TaskID, params.RunID, params.Scope, params.ScopeKey, "memory summary"); err != nil {
			return err
		}
		if params.SourceTranscriptID != nil {
			transcript, err := store.getConversationTranscriptTx(ctx, tx, *params.SourceTranscriptID)
			if err != nil {
				return err
			}
			if params.Scope != transcript.Scope || params.ScopeKey != transcript.ScopeKey {
				return fmt.Errorf("memory summary scope %q/%q does not match source transcript scope %q/%q", params.Scope, params.ScopeKey, transcript.Scope, transcript.ScopeKey)
			}
			switch {
			case transcript.ProjectID != nil && params.ProjectID == nil:
				return fmt.Errorf("memory summary sourced from transcript %d requires matching project", transcript.ID)
			case transcript.ProjectID == nil && params.ProjectID != nil:
				return fmt.Errorf("memory summary project %d does not match global source transcript %d", *params.ProjectID, transcript.ID)
			case transcript.ProjectID != nil && params.ProjectID != nil && *transcript.ProjectID != *params.ProjectID:
				return fmt.Errorf("memory summary project %d does not match source transcript project %d", *params.ProjectID, *transcript.ProjectID)
			}
			if params.TaskID != nil {
				if transcript.TaskID == nil || *transcript.TaskID != *params.TaskID {
					return fmt.Errorf("memory summary task %d does not match source transcript task", *params.TaskID)
				}
			}
			if params.RunID != nil {
				if transcript.RunID == nil || *transcript.RunID != *params.RunID {
					return fmt.Errorf("memory summary run %d does not match source transcript run", *params.RunID)
				}
			}
		}

		result, err := tx.ExecContext(ctx, `
			INSERT INTO memory_summaries (
				project_id,
				source_transcript_id,
				task_id,
				run_id,
				scope,
				scope_key,
				memory_type,
				summary,
				details_json,
				created_at,
				updated_at
			)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			nullInt64(params.ProjectID),
			nullInt64(params.SourceTranscriptID),
			nullInt64(params.TaskID),
			nullInt64(params.RunID),
			params.Scope,
			params.ScopeKey,
			params.MemoryType,
			params.Summary,
			params.DetailsJSON,
			formatTime(now),
			formatTime(now),
		)
		if err != nil {
			return err
		}

		summaryID, err := result.LastInsertId()
		if err != nil {
			return err
		}

		summary = MemorySummary{
			ID:                 summaryID,
			ProjectID:          params.ProjectID,
			SourceTranscriptID: params.SourceTranscriptID,
			TaskID:             params.TaskID,
			RunID:              params.RunID,
			Scope:              params.Scope,
			ScopeKey:           params.ScopeKey,
			MemoryType:         params.MemoryType,
			Summary:            params.Summary,
			DetailsJSON:        params.DetailsJSON,
			CreatedAt:          now,
			UpdatedAt:          now,
		}

		if err := appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamMemorySummary,
			StreamID:   summary.ID,
			EventType:  runtimeevents.EventMemorySummaryRecorded,
			Scope:      summary.Scope,
			ProjectID:  summary.ProjectID,
			TaskID:     summary.TaskID,
			RunID:      summary.RunID,
			Payload: runtimeevents.MemorySummaryRecordedPayload{
				Scope:              summary.Scope,
				ScopeKey:           summary.ScopeKey,
				MemoryType:         summary.MemoryType,
				SourceTranscriptID: summary.SourceTranscriptID,
				TaskID:             summary.TaskID,
				RunID:              summary.RunID,
			},
			OccurredAt: now,
		}); err != nil {
			return err
		}
		if payload, ok := memoryProposalEventPayload(summary); ok && payload.Status == "pending" {
			return appendEventTx(ctx, tx, eventInsert{
				StreamType: runtimeevents.StreamMemorySummary,
				StreamID:   summary.ID,
				EventType:  runtimeevents.EventMemoryProposalCreated,
				Scope:      summary.Scope,
				ProjectID:  summary.ProjectID,
				TaskID:     summary.TaskID,
				RunID:      summary.RunID,
				Payload:    payload,
				OccurredAt: now,
			})
		}
		return nil
	})

	return summary, err
}

func (store *Store) UpdateMemorySummaryDetails(ctx context.Context, params UpdateMemorySummaryDetailsParams) (MemorySummary, error) {
	now := store.now()
	var summary MemorySummary

	params.DetailsJSON = strings.TrimSpace(params.DetailsJSON)
	if params.MemoryID <= 0 {
		return MemorySummary{}, fmt.Errorf("memory summary id must be positive")
	}
	if params.DetailsJSON == "" {
		return MemorySummary{}, fmt.Errorf("memory summary details are required")
	}

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		current, err := store.getMemorySummaryTx(ctx, tx, params.MemoryID)
		if err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE memory_summaries
			SET details_json = ?, updated_at = ?
			WHERE id = ?
		`, params.DetailsJSON, formatTime(now), params.MemoryID); err != nil {
			return err
		}

		current.DetailsJSON = params.DetailsJSON
		current.UpdatedAt = now
		summary = current

		if err := appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamMemorySummary,
			StreamID:   summary.ID,
			EventType:  runtimeevents.EventMemorySummaryUpdated,
			Scope:      summary.Scope,
			ProjectID:  summary.ProjectID,
			TaskID:     summary.TaskID,
			RunID:      summary.RunID,
			Payload: runtimeevents.MemorySummaryUpdatedPayload{
				Scope:              summary.Scope,
				ScopeKey:           summary.ScopeKey,
				MemoryType:         summary.MemoryType,
				SourceTranscriptID: summary.SourceTranscriptID,
				TaskID:             summary.TaskID,
				RunID:              summary.RunID,
			},
			OccurredAt: now,
		}); err != nil {
			return err
		}
		if payload, ok := memoryProposalEventPayload(summary); ok && memoryProposalResolvedStatus(payload.Status) {
			return appendEventTx(ctx, tx, eventInsert{
				StreamType: runtimeevents.StreamMemorySummary,
				StreamID:   summary.ID,
				EventType:  runtimeevents.EventMemoryProposalResolved,
				Scope:      summary.Scope,
				ProjectID:  summary.ProjectID,
				TaskID:     summary.TaskID,
				RunID:      summary.RunID,
				Payload:    payload,
				OccurredAt: now,
			})
		}
		return nil
	})

	return summary, err
}

func memoryProposalEventPayload(summary MemorySummary) (runtimeevents.MemoryProposalPayload, bool) {
	var details struct {
		Schema   string `json:"schema"`
		Status   string `json:"status"`
		Approval string `json:"approval"`
		Source   struct {
			Type string `json:"type"`
			ID   string `json:"id"`
			Key  string `json:"key"`
		} `json:"source"`
		Provenance struct {
			ReviewedBy   string `json:"reviewed_by"`
			ReviewReason string `json:"review_reason"`
		} `json:"provenance"`
		Safety struct {
			Sensitivity string `json:"sensitivity"`
		} `json:"safety"`
	}
	if err := json.Unmarshal([]byte(summary.DetailsJSON), &details); err != nil {
		return runtimeevents.MemoryProposalPayload{}, false
	}
	if strings.TrimSpace(details.Schema) != "memory_proposal.v1" {
		return runtimeevents.MemoryProposalPayload{}, false
	}
	status := strings.TrimSpace(details.Status)
	if status == "" {
		status = strings.TrimSpace(details.Approval)
	}
	payload := runtimeevents.MemoryProposalPayload{
		MemoryID:    summary.ID,
		Scope:       summary.Scope,
		ScopeKey:    summary.ScopeKey,
		MemoryType:  summary.MemoryType,
		Status:      status,
		Decision:    memoryProposalDecisionForStatus(status),
		SourceType:  details.Source.Type,
		SourceID:    details.Source.ID,
		SourceKey:   details.Source.Key,
		Sensitivity: details.Safety.Sensitivity,
		ReviewedBy:  details.Provenance.ReviewedBy,
		Reason:      details.Provenance.ReviewReason,
	}
	return payload, true
}

func memoryProposalResolvedStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "accepted", "rejected", "archived":
		return true
	default:
		return false
	}
}

func memoryProposalDecisionForStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "accepted":
		return "accept"
	case "rejected":
		return "reject"
	case "archived":
		return "archive"
	default:
		return ""
	}
}

func (store *Store) ListMemorySummaries(ctx context.Context, params ListMemorySummariesParams) ([]MemorySummary, error) {
	return store.listMemorySummariesQuery(ctx, store.db, params)
}

func (store *Store) listMemorySummariesTx(ctx context.Context, tx *sql.Tx, params RecordMemorySummaryParams) ([]MemorySummary, error) {
	return store.listMemorySummariesQuery(ctx, tx, ListMemorySummariesParams{
		ProjectID:          params.ProjectID,
		SourceTranscriptID: params.SourceTranscriptID,
		TaskID:             params.TaskID,
		RunID:              params.RunID,
		Scope:              params.Scope,
		ScopeKey:           params.ScopeKey,
		MemoryType:         params.MemoryType,
	})
}

func (store *Store) listMemorySummariesQuery(ctx context.Context, querier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, params ListMemorySummariesParams) ([]MemorySummary, error) {
	query := `
		SELECT
			id,
			project_id,
			source_transcript_id,
			task_id,
			run_id,
			scope,
			scope_key,
			memory_type,
			summary,
			details_json,
			created_at,
			updated_at
		FROM memory_summaries
		WHERE 1 = 1
	`
	var args []any
	if params.ProjectID != nil {
		query += ` AND project_id = ?`
		args = append(args, *params.ProjectID)
	}
	if params.SourceTranscriptID != nil {
		query += ` AND source_transcript_id = ?`
		args = append(args, *params.SourceTranscriptID)
	}
	if params.TaskID != nil {
		query += ` AND task_id = ?`
		args = append(args, *params.TaskID)
	}
	if params.RunID != nil {
		query += ` AND run_id = ?`
		args = append(args, *params.RunID)
	}
	if params.Scope != "" {
		query += ` AND scope = ?`
		args = append(args, params.Scope)
	}
	if params.ScopeKey != "" {
		query += ` AND scope_key = ?`
		args = append(args, params.ScopeKey)
	}
	if params.MemoryType != "" {
		query += ` AND memory_type = ?`
		args = append(args, params.MemoryType)
	}
	query += ` ORDER BY id ASC`

	rows, err := querier.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var summaries []MemorySummary
	for rows.Next() {
		summary, err := scanMemorySummary(rows)
		if err != nil {
			return nil, err
		}
		summaries = append(summaries, summary)
	}

	return summaries, rows.Err()
}

func (store *Store) GetWorkspaceProfile(ctx context.Context, workspaceID int64) (WorkspaceProfile, error) {
	return scanWorkspaceProfile(store.db.QueryRowContext(ctx, `
		SELECT
			id,
			workspace_id,
			preferences_json,
			boundaries_json,
			cadence_defaults_json,
			created_at,
			updated_at
		FROM workspace_profile
		WHERE workspace_id = ?
	`, workspaceID))
}

func (store *Store) UpsertWorkspaceProfile(ctx context.Context, params UpsertWorkspaceProfileParams) (WorkspaceProfile, error) {
	now := store.now()
	var profile WorkspaceProfile

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO workspace_profile (
				workspace_id,
				preferences_json,
				boundaries_json,
				cadence_defaults_json,
				created_at,
				updated_at
			)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(workspace_id) DO UPDATE SET
				preferences_json = excluded.preferences_json,
				boundaries_json = excluded.boundaries_json,
				cadence_defaults_json = excluded.cadence_defaults_json,
				updated_at = excluded.updated_at
		`,
			params.WorkspaceID,
			params.PreferencesJSON,
			params.BoundariesJSON,
			params.CadenceDefaultsJSON,
			formatTime(now),
			formatTime(now),
		); err != nil {
			return err
		}

		record, err := scanWorkspaceProfile(tx.QueryRowContext(ctx, `
			SELECT
				id,
				workspace_id,
				preferences_json,
				boundaries_json,
				cadence_defaults_json,
				created_at,
				updated_at
			FROM workspace_profile
			WHERE workspace_id = ?
		`, params.WorkspaceID))
		if err != nil {
			return err
		}
		profile = record
		return nil
	})

	return profile, err
}

func (store *Store) CreateFollowUpObligation(ctx context.Context, params CreateFollowUpObligationParams) (FollowUpObligation, error) {
	now := store.now()
	var obligation FollowUpObligation

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			INSERT INTO follow_up_obligations (
				workspace_id,
				initiative_id,
				companion_id,
				target_project_id,
				title,
				status,
				cadence_json,
				next_due_at,
				last_materialized_at,
				last_completed_at,
				policy_json,
				created_at,
				updated_at
			)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, NULL, NULL, ?, ?, ?)
		`,
			params.WorkspaceID,
			nullInt64(params.InitiativeID),
			nullInt64(params.CompanionID),
			params.TargetProjectID,
			params.Title,
			params.Status,
			params.CadenceJSON,
			formatTime(params.NextDueAt),
			params.PolicyJSON,
			formatTime(now),
			formatTime(now),
		)
		if err != nil {
			return err
		}

		obligationID, err := result.LastInsertId()
		if err != nil {
			return err
		}

		obligation, err = store.getFollowUpObligationTx(ctx, tx, obligationID)
		return err
	})

	return obligation, err
}

func (store *Store) GetFollowUpObligation(ctx context.Context, obligationID int64) (FollowUpObligation, error) {
	return store.getFollowUpObligationQuery(ctx, store.db, obligationID)
}

func (store *Store) ListFollowUpObligations(ctx context.Context, params ListFollowUpObligationsParams) ([]FollowUpObligation, error) {
	if params.WorkspaceID <= 0 {
		return nil, fmt.Errorf("workspace ID is required")
	}

	query := `
		SELECT
			id,
			workspace_id,
			initiative_id,
			companion_id,
			target_project_id,
			title,
			status,
			cadence_json,
			next_due_at,
			last_materialized_at,
			last_completed_at,
			policy_json,
			created_at,
			updated_at
		FROM follow_up_obligations
		WHERE workspace_id = ?
	`
	args := []any{params.WorkspaceID}
	if params.InitiativeID != nil {
		query += ` AND initiative_id = ?`
		args = append(args, *params.InitiativeID)
	}
	if status := strings.TrimSpace(params.Status); status != "" {
		query += ` AND status = ?`
		args = append(args, status)
	}
	query += ` ORDER BY next_due_at ASC, id ASC`

	rows, err := store.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var obligations []FollowUpObligation
	for rows.Next() {
		obligation, err := scanFollowUpObligation(rows)
		if err != nil {
			return nil, err
		}
		obligations = append(obligations, obligation)
	}
	return obligations, rows.Err()
}

func (store *Store) RecordFollowUpMaterialization(ctx context.Context, params RecordFollowUpMaterializationParams) (FollowUpObligation, error) {
	now := store.now()
	var obligation FollowUpObligation

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		updates := []string{"last_materialized_at = ?", "updated_at = ?"}
		args := []any{formatTime(params.LastMaterializedAt), formatTime(now)}
		if params.NextDueAt != nil {
			updates = append(updates, "next_due_at = ?")
			args = append(args, formatTime(*params.NextDueAt))
		}
		args = append(args, params.ObligationID)

		if _, err := tx.ExecContext(ctx, `
			UPDATE follow_up_obligations
			SET `+strings.Join(updates, ", ")+`
			WHERE id = ?
		`, args...); err != nil {
			return err
		}

		var err error
		obligation, err = store.getFollowUpObligationTx(ctx, tx, params.ObligationID)
		return err
	})

	return obligation, err
}

func (store *Store) UpdateFollowUpObligation(ctx context.Context, params UpdateFollowUpObligationParams) (FollowUpObligation, error) {
	now := store.now()
	var obligation FollowUpObligation

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		updates := []string{"status = ?", "updated_at = ?"}
		args := []any{params.Status, formatTime(now)}
		if params.NextDueAt != nil {
			updates = append(updates, "next_due_at = ?")
			args = append(args, formatTime(*params.NextDueAt))
		}
		if params.LastMaterializedAt != nil {
			updates = append(updates, "last_materialized_at = ?")
			args = append(args, formatTime(*params.LastMaterializedAt))
		}
		if params.LastCompletedAt != nil {
			updates = append(updates, "last_completed_at = ?")
			args = append(args, formatTime(*params.LastCompletedAt))
		}
		args = append(args, params.ObligationID)

		if _, err := tx.ExecContext(ctx, `
			UPDATE follow_up_obligations
			SET `+strings.Join(updates, ", ")+`
			WHERE id = ?
		`, args...); err != nil {
			return err
		}

		var err error
		obligation, err = store.getFollowUpObligationTx(ctx, tx, params.ObligationID)
		return err
	})

	return obligation, err
}

func (store *Store) RepairFollowUpObligationTargets(ctx context.Context, defaultTargetProjectID int64) (int64, error) {
	if defaultTargetProjectID <= 0 {
		return 0, fmt.Errorf("default target project ID is required")
	}

	now := store.now()
	var repaired int64

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			UPDATE follow_up_obligations
			SET target_project_id = COALESCE(
				(SELECT linked_project_id FROM initiatives WHERE initiatives.id = follow_up_obligations.initiative_id),
				?
			),
			updated_at = ?
			WHERE target_project_id IS NULL
		`, defaultTargetProjectID, formatTime(now))
		if err != nil {
			return err
		}

		repaired, err = result.RowsAffected()
		return err
	})

	return repaired, err
}

func (store *Store) RepairFollowUpObligationLinkedTargets(ctx context.Context) (int64, error) {
	now := store.now()
	var repaired int64

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			UPDATE follow_up_obligations
			SET target_project_id = (
				SELECT linked_project_id
				FROM initiatives
				WHERE initiatives.id = follow_up_obligations.initiative_id
			),
			updated_at = ?
			WHERE target_project_id IS NULL
			  AND initiative_id IS NOT NULL
			  AND EXISTS (
				SELECT 1
				FROM initiatives
				WHERE initiatives.id = follow_up_obligations.initiative_id
				  AND initiatives.linked_project_id IS NOT NULL
			)
		`, formatTime(now))
		if err != nil {
			return err
		}

		repaired, err = result.RowsAffected()
		return err
	})

	return repaired, err
}

func (store *Store) GetTaskByFollowUpOccurrence(ctx context.Context, obligationID int64, occurrenceKey string) (Task, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT
			id,
			project_id,
			key,
			title,
			acceptance_criteria_json,
			action_key,
			status,
			scope,
			requested_by,
			workspace_id,
			initiative_id,
			companion_id,
			follow_up_obligation_id,
			follow_up_occurrence_key,
			work_kind,
			execution_intent,
			execution_intent_source,
			summary,
			terminal_reason,
			artifacts_json,
			current_run_id,
			next_eligible_at,
			priority,
			last_error,
			retry_count,
			max_attempts,
			blocked_reason,
			created_at,
			updated_at
		FROM tasks
		WHERE follow_up_obligation_id = ? AND follow_up_occurrence_key = ?
	`, obligationID, occurrenceKey)
	return scanTask(row)
}

func (store *Store) SetProjectTransition(ctx context.Context, params SetProjectTransitionParams) (ProjectTransition, error) {
	now := store.now()
	var transition ProjectTransition

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		project, err := store.getProjectTx(ctx, tx, params.ProjectID)
		if err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			INSERT INTO project_transitions (
				project_id,
				state,
				controller,
				limited_actions_json,
				notes,
				changed_by,
				changed_at
			)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(project_id) DO UPDATE SET
				state = excluded.state,
				controller = excluded.controller,
				limited_actions_json = excluded.limited_actions_json,
				notes = excluded.notes,
				changed_by = excluded.changed_by,
				changed_at = excluded.changed_at
		`,
			params.ProjectID,
			params.State,
			params.Controller,
			params.LimitedActionsJSON,
			params.Notes,
			params.ChangedBy,
			formatTime(now),
		); err != nil {
			return err
		}

		row := tx.QueryRowContext(ctx, `
			SELECT project_id, state, controller, limited_actions_json, notes, changed_by, changed_at
			FROM project_transitions
			WHERE project_id = ?
		`, params.ProjectID)
		transition, err = scanProjectTransition(row)
		if err != nil {
			return err
		}

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamProject,
			StreamID:   project.ID,
			EventType:  runtimeevents.EventProjectTransitionChanged,
			Scope:      project.Scope,
			ProjectID:  &project.ID,
			Payload: runtimeevents.ProjectTransitionChangedPayload{
				State:          transition.State,
				Controller:     transition.Controller,
				LimitedActions: transition.LimitedActionsJSON,
				Notes:          transition.Notes,
				ChangedBy:      transition.ChangedBy,
			},
			OccurredAt: now,
		})
	})

	return transition, err
}

func (store *Store) GetProjectTransition(ctx context.Context, projectID int64) (ProjectTransition, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT project_id, state, controller, limited_actions_json, notes, changed_by, changed_at
		FROM project_transitions
		WHERE project_id = ?
	`, projectID)
	return scanProjectTransition(row)
}

func (store *Store) RecordProjectTransitionReport(ctx context.Context, params RecordProjectTransitionReportParams) (ProjectTransitionReport, error) {
	now := store.now()
	var report ProjectTransitionReport

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		project, err := store.getProjectTx(ctx, tx, params.ProjectID)
		if err != nil {
			return err
		}

		result, err := tx.ExecContext(ctx, `
			INSERT INTO project_transition_reports (project_id, report_type, summary, details_json, recorded_at)
			VALUES (?, ?, ?, ?, ?)
		`,
			params.ProjectID,
			params.ReportType,
			params.Summary,
			params.DetailsJSON,
			formatTime(now),
		)
		if err != nil {
			return err
		}

		reportID, err := result.LastInsertId()
		if err != nil {
			return err
		}

		report = ProjectTransitionReport{
			ID:          reportID,
			ProjectID:   params.ProjectID,
			ReportType:  params.ReportType,
			Summary:     params.Summary,
			DetailsJSON: params.DetailsJSON,
			RecordedAt:  now,
		}

		eventType := runtimeevents.EventProjectShadowObservationRecorded
		switch params.ReportType {
		case "shadow_observation":
			eventType = runtimeevents.EventProjectShadowObservationRecorded
		case "compare_report":
			eventType = runtimeevents.EventProjectCompareReportRecorded
		default:
			return fmt.Errorf("unsupported transition report type %q", params.ReportType)
		}

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamProject,
			StreamID:   project.ID,
			EventType:  eventType,
			Scope:      project.Scope,
			ProjectID:  &project.ID,
			Payload: runtimeevents.ProjectTransitionReportRecordedPayload{
				ReportType: report.ReportType,
				Summary:    report.Summary,
			},
			OccurredAt: now,
		})
	})

	return report, err
}

func (store *Store) RecordProjectTransitionDenied(ctx context.Context, projectID int64, actionClass string, reason string) error {
	now := store.now()

	return store.withTx(ctx, func(tx *sql.Tx) error {
		project, err := store.getProjectTx(ctx, tx, projectID)
		if err != nil {
			return err
		}

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamProject,
			StreamID:   project.ID,
			EventType:  runtimeevents.EventProjectTransitionDenied,
			Scope:      project.Scope,
			ProjectID:  &project.ID,
			Payload: runtimeevents.ProjectTransitionDeniedPayload{
				ActionClass: actionClass,
				Reason:      reason,
			},
			OccurredAt: now,
		})
	})
}

func (store *Store) ListProjectTransitionReports(ctx context.Context, projectID int64) ([]ProjectTransitionReport, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT id, project_id, report_type, summary, details_json, recorded_at
		FROM project_transition_reports
		WHERE project_id = ?
		ORDER BY id ASC
	`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var reports []ProjectTransitionReport
	for rows.Next() {
		report, err := scanProjectTransitionReport(rows)
		if err != nil {
			return nil, err
		}
		reports = append(reports, report)
	}

	return reports, rows.Err()
}

func (store *Store) CreateLearningProposal(ctx context.Context, params CreateLearningProposalParams) (LearningProposal, error) {
	now := store.now()
	var proposal LearningProposal

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			INSERT INTO learning_proposals (
				project_id,
				proposal_type,
				scope,
				target_key,
				summary,
				hypothesis,
				change_payload_json,
				status,
				created_by,
				created_at,
				updated_at
			)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			nullInt64(params.ProjectID),
			params.ProposalType,
			params.Scope,
			params.TargetKey,
			params.Summary,
			params.Hypothesis,
			params.ChangePayloadJSON,
			params.Status,
			params.CreatedBy,
			formatTime(now),
			formatTime(now),
		)
		if err != nil {
			return err
		}

		proposalID, err := result.LastInsertId()
		if err != nil {
			return err
		}

		proposal = LearningProposal{
			ID:                proposalID,
			ProjectID:         params.ProjectID,
			ProposalType:      params.ProposalType,
			Scope:             params.Scope,
			TargetKey:         params.TargetKey,
			Summary:           params.Summary,
			Hypothesis:        params.Hypothesis,
			ChangePayloadJSON: params.ChangePayloadJSON,
			Status:            params.Status,
			CreatedBy:         params.CreatedBy,
			CreatedAt:         now,
			UpdatedAt:         now,
		}

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamLearningProposal,
			StreamID:   proposal.ID,
			EventType:  runtimeevents.EventLearningProposalCreated,
			Scope:      proposal.Scope,
			ProjectID:  proposal.ProjectID,
			Payload: runtimeevents.LearningProposalCreatedPayload{
				ProposalType: proposal.ProposalType,
				Scope:        proposal.Scope,
				TargetKey:    proposal.TargetKey,
				Status:       proposal.Status,
				Summary:      proposal.Summary,
			},
			OccurredAt: now,
		})
	})

	return proposal, err
}

func (store *Store) UpdateLearningProposalStatus(ctx context.Context, params UpdateLearningProposalStatusParams) (LearningProposal, error) {
	now := store.now()
	var proposal LearningProposal

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		current, err := store.getLearningProposalTx(ctx, tx, params.ProposalID)
		if err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE learning_proposals
			SET status = ?, updated_at = ?
			WHERE id = ?
		`, params.Status, formatTime(now), params.ProposalID); err != nil {
			return err
		}

		current.Status = params.Status
		current.UpdatedAt = now
		proposal = current

		var eventType runtimeevents.Type
		switch params.Status {
		case "submitted":
			eventType = runtimeevents.EventLearningProposalSubmitted
		case "promotion_ready":
			eventType = runtimeevents.EventLearningProposalPromotionReady
		case "rejected":
			eventType = runtimeevents.EventLearningProposalRejected
		default:
			return nil
		}

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamLearningProposal,
			StreamID:   proposal.ID,
			EventType:  eventType,
			Scope:      proposal.Scope,
			ProjectID:  proposal.ProjectID,
			Payload: runtimeevents.LearningProposalStatusPayload{
				Status: proposal.Status,
			},
			OccurredAt: now,
		})
	})

	return proposal, err
}

func (store *Store) GetLearningProposal(ctx context.Context, proposalID int64) (LearningProposal, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT id, project_id, proposal_type, scope, target_key, summary, hypothesis, change_payload_json, status, created_by, created_at, updated_at
		FROM learning_proposals
		WHERE id = ?
	`, proposalID)
	return scanLearningProposal(row)
}

func (store *Store) RecordLearningEvaluation(ctx context.Context, params RecordLearningEvaluationParams) (LearningEvaluation, error) {
	now := store.now()
	var evaluation LearningEvaluation

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		proposal, err := store.getLearningProposalTx(ctx, tx, params.ProposalID)
		if err != nil {
			return err
		}

		result, err := tx.ExecContext(ctx, `
			INSERT INTO learning_evaluations (
				proposal_id,
				fixture_key,
				mode,
				score,
				baseline_summary_json,
				candidate_summary_json,
				result_summary,
				outcome,
				recorded_at
			)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			params.ProposalID,
			params.FixtureKey,
			params.Mode,
			params.Score,
			params.BaselineSummaryJSON,
			params.CandidateSummaryJSON,
			params.ResultSummary,
			params.Outcome,
			formatTime(now),
		)
		if err != nil {
			return err
		}

		evaluationID, err := result.LastInsertId()
		if err != nil {
			return err
		}

		evaluation = LearningEvaluation{
			ID:                   evaluationID,
			ProposalID:           params.ProposalID,
			FixtureKey:           params.FixtureKey,
			Mode:                 params.Mode,
			Score:                params.Score,
			BaselineSummaryJSON:  params.BaselineSummaryJSON,
			CandidateSummaryJSON: params.CandidateSummaryJSON,
			ResultSummary:        params.ResultSummary,
			Outcome:              params.Outcome,
			RecordedAt:           now,
		}

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamLearningEvaluation,
			StreamID:   evaluation.ID,
			EventType:  runtimeevents.EventLearningEvaluationRecorded,
			Scope:      proposal.Scope,
			ProjectID:  proposal.ProjectID,
			Payload: runtimeevents.LearningEvaluationRecordedPayload{
				ProposalID: evaluation.ProposalID,
				FixtureKey: evaluation.FixtureKey,
				Mode:       evaluation.Mode,
				Score:      evaluation.Score,
				Outcome:    evaluation.Outcome,
			},
			OccurredAt: now,
		})
	})

	return evaluation, err
}

func (store *Store) ListLearningEvaluations(ctx context.Context, proposalID int64) ([]LearningEvaluation, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT id, proposal_id, fixture_key, mode, score, baseline_summary_json, candidate_summary_json, result_summary, outcome, recorded_at
		FROM learning_evaluations
		WHERE proposal_id = ?
		ORDER BY id ASC
	`, proposalID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var evaluations []LearningEvaluation
	for rows.Next() {
		evaluation, err := scanLearningEvaluation(rows)
		if err != nil {
			return nil, err
		}
		evaluations = append(evaluations, evaluation)
	}

	return evaluations, rows.Err()
}

func (store *Store) PromoteLearningProposal(ctx context.Context, params PromoteLearningProposalParams) (LearningPromotion, error) {
	now := store.now()
	var promotion LearningPromotion

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		proposal, err := store.getLearningProposalTx(ctx, tx, params.ProposalID)
		if err != nil {
			return err
		}

		var supersedesPromotionID *int64
		active, err := store.getActiveLearningPromotionForTargetTx(ctx, tx, proposal.ProposalType, proposal.Scope, proposal.TargetKey)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if err == nil {
			if _, err := tx.ExecContext(ctx, `
				UPDATE learning_promotions
				SET status = ?
				WHERE id = ?
			`, "superseded", active.ID); err != nil {
				return err
			}
			supersedesPromotionID = &active.ID
		}

		result, err := tx.ExecContext(ctx, `
			INSERT INTO learning_promotions (
				proposal_id,
				proposal_type,
				scope,
				target_key,
				status,
				supersedes_promotion_id,
				promoted_by,
				promoted_at,
				rollback_reason
			)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, '')
		`,
			proposal.ID,
			proposal.ProposalType,
			proposal.Scope,
			proposal.TargetKey,
			"active",
			nullInt64(supersedesPromotionID),
			params.PromotedBy,
			formatTime(now),
		)
		if err != nil {
			return err
		}

		promotionID, err := result.LastInsertId()
		if err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE learning_proposals
			SET status = ?, updated_at = ?
			WHERE id = ?
		`, "promoted", formatTime(now), proposal.ID); err != nil {
			return err
		}

		promotion = LearningPromotion{
			ID:                    promotionID,
			ProposalID:            proposal.ID,
			ProposalType:          proposal.ProposalType,
			Scope:                 proposal.Scope,
			TargetKey:             proposal.TargetKey,
			Status:                "active",
			SupersedesPromotionID: supersedesPromotionID,
			PromotedBy:            params.PromotedBy,
			PromotedAt:            now,
		}

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamLearningPromotion,
			StreamID:   promotion.ID,
			EventType:  runtimeevents.EventLearningPromotionApplied,
			Scope:      proposal.Scope,
			ProjectID:  proposal.ProjectID,
			Payload: runtimeevents.LearningPromotionAppliedPayload{
				ProposalID:            promotion.ProposalID,
				ProposalType:          promotion.ProposalType,
				Scope:                 promotion.Scope,
				TargetKey:             promotion.TargetKey,
				Status:                promotion.Status,
				SupersedesPromotionID: promotion.SupersedesPromotionID,
			},
			OccurredAt: now,
		})
	})

	return promotion, err
}

func (store *Store) GetLearningPromotion(ctx context.Context, promotionID int64) (LearningPromotion, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT id, proposal_id, proposal_type, scope, target_key, status, supersedes_promotion_id, promoted_by, promoted_at, rolled_back_by, rolled_back_at, rollback_reason
		FROM learning_promotions
		WHERE id = ?
	`, promotionID)
	return scanLearningPromotion(row)
}

func (store *Store) ListActiveLearningPromotions(ctx context.Context) ([]LearningPromotion, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT id, proposal_id, proposal_type, scope, target_key, status, supersedes_promotion_id, promoted_by, promoted_at, rolled_back_by, rolled_back_at, rollback_reason
		FROM learning_promotions
		WHERE status = 'active'
		ORDER BY id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var promotions []LearningPromotion
	for rows.Next() {
		promotion, err := scanLearningPromotion(rows)
		if err != nil {
			return nil, err
		}
		promotions = append(promotions, promotion)
	}

	return promotions, rows.Err()
}

func (store *Store) RollbackLearningPromotion(ctx context.Context, params RollbackLearningPromotionParams) (LearningPromotion, error) {
	now := store.now()
	var rolledBack LearningPromotion

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		current, err := store.getLearningPromotionTx(ctx, tx, params.PromotionID)
		if err != nil {
			return err
		}
		if current.Status != "active" {
			return fmt.Errorf("learning promotion %d is not active", current.ID)
		}

		proposal, err := store.getLearningProposalTx(ctx, tx, current.ProposalID)
		if err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE learning_promotions
			SET status = ?, rolled_back_by = ?, rolled_back_at = ?, rollback_reason = ?
			WHERE id = ?
		`, "rolled_back", params.RolledBackBy, formatTime(now), params.RollbackReason, current.ID); err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE learning_proposals
			SET status = ?, updated_at = ?
			WHERE id = ?
		`, "rolled_back", formatTime(now), current.ProposalID); err != nil {
			return err
		}

		var restoredPromotionID *int64
		if current.SupersedesPromotionID != nil {
			if _, err := tx.ExecContext(ctx, `
				UPDATE learning_promotions
				SET status = ?
				WHERE id = ?
			`, "active", *current.SupersedesPromotionID); err != nil {
				return err
			}
			restoredPromotionID = current.SupersedesPromotionID

			restoredPromotion, err := store.getLearningPromotionTx(ctx, tx, *current.SupersedesPromotionID)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `
				UPDATE learning_proposals
				SET status = ?, updated_at = ?
				WHERE id = ?
			`, "promoted", formatTime(now), restoredPromotion.ProposalID); err != nil {
				return err
			}
		}

		rolledBack = current
		rolledBack.Status = "rolled_back"
		rolledBack.RolledBackBy = params.RolledBackBy
		rolledBack.RolledBackAt = &now
		rolledBack.RollbackReason = params.RollbackReason

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamLearningPromotion,
			StreamID:   current.ID,
			EventType:  runtimeevents.EventLearningPromotionRolledBack,
			Scope:      proposal.Scope,
			ProjectID:  proposal.ProjectID,
			Payload: runtimeevents.LearningPromotionRolledBackPayload{
				ProposalID:          current.ProposalID,
				RolledBackBy:        params.RolledBackBy,
				RollbackReason:      params.RollbackReason,
				RestoredPromotionID: restoredPromotionID,
			},
			OccurredAt: now,
		})
	})

	return rolledBack, err
}

func (store *Store) GetTask(ctx context.Context, taskID int64) (Task, error) {
	return store.getTaskQuery(ctx, store.db, taskID)
}

func (store *Store) GetTaskByProjectAndKey(ctx context.Context, projectID int64, key string) (Task, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT id, project_id, key, title, acceptance_criteria_json, action_key, status, scope, requested_by, workspace_id, initiative_id, companion_id, follow_up_obligation_id, follow_up_occurrence_key, work_kind, execution_intent, execution_intent_source, summary, terminal_reason, artifacts_json, current_run_id, next_eligible_at, priority, last_error, retry_count, max_attempts, blocked_reason, created_at, updated_at
		FROM tasks
		WHERE project_id = ? AND key = ?
	`, projectID, key)
	return scanTask(row)
}

func (store *Store) ListTasksByWorkKindAndStatus(ctx context.Context, workKind, status string) ([]Task, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT id, project_id, key, title, acceptance_criteria_json, action_key, status, scope, requested_by, workspace_id, initiative_id, companion_id, follow_up_obligation_id, follow_up_occurrence_key, work_kind, execution_intent, execution_intent_source, summary, terminal_reason, artifacts_json, current_run_id, next_eligible_at, priority, last_error, retry_count, max_attempts, blocked_reason, created_at, updated_at
		FROM tasks
		WHERE work_kind = ? AND status = ?
		ORDER BY id ASC
	`, workKind, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tasks []Task
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}

	return tasks, rows.Err()
}

func (store *Store) ListEligibleQueuedTasks(ctx context.Context, now time.Time) ([]Task, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT id, project_id, key, title, acceptance_criteria_json, action_key, status, scope, requested_by, workspace_id, initiative_id, companion_id, follow_up_obligation_id, follow_up_occurrence_key, work_kind, execution_intent, execution_intent_source, summary, terminal_reason, artifacts_json, current_run_id, next_eligible_at, priority, last_error, retry_count, max_attempts, blocked_reason, created_at, updated_at
		FROM tasks
		WHERE status = 'queued'
		  AND next_eligible_at <= ?
		ORDER BY priority ASC, next_eligible_at ASC, id ASC
	`, formatTime(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tasks []Task
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}

	return tasks, rows.Err()
}

func (store *Store) ListTasksMissingExecutionIntent(ctx context.Context) ([]Task, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT id, project_id, key, title, acceptance_criteria_json, action_key, status, scope, requested_by, workspace_id, initiative_id, companion_id, follow_up_obligation_id, follow_up_occurrence_key, work_kind, execution_intent, execution_intent_source, summary, terminal_reason, artifacts_json, current_run_id, next_eligible_at, priority, last_error, retry_count, max_attempts, blocked_reason, created_at, updated_at
		FROM tasks
		WHERE COALESCE(NULLIF(TRIM(execution_intent), ''), '') = ''
		ORDER BY id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tasks []Task
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}

	return tasks, rows.Err()
}

func (store *Store) GetWorkspaceByKey(ctx context.Context, key string) (Workspace, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT
			w.id,
			w.key,
			w.name,
			w.owner_ref,
			w.default_companion_key,
			w.status,
			COALESCE(NULLIF(p.policy_json, ''), '{}') AS policy_json,
			w.created_at,
			w.updated_at
		FROM workspaces w
		LEFT JOIN workspace_policies p ON p.workspace_id = w.id
		WHERE w.key = ?
	`, key)
	return scanWorkspace(row)
}

func (store *Store) UpdateWorkspacePolicy(ctx context.Context, params UpdateWorkspacePolicyParams) (Workspace, error) {
	now := store.now()
	var workspace Workspace

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		current, err := store.getWorkspaceTx(ctx, tx, params.WorkspaceID)
		if err != nil {
			return err
		}

		policyJSON := params.PolicyJSON
		if policyJSON == "" {
			policyJSON = `{}`
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE workspaces
			SET updated_at = ?
			WHERE id = ?
		`, formatTime(now), params.WorkspaceID); err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			INSERT INTO workspace_policies (workspace_id, policy_json, created_at, updated_at)
			VALUES (?, ?, ?, ?)
			ON CONFLICT(workspace_id) DO UPDATE SET
				policy_json = excluded.policy_json,
				updated_at = excluded.updated_at
		`, params.WorkspaceID, policyJSON, formatTime(now), formatTime(now)); err != nil {
			return err
		}

		current.PolicyJSON = policyJSON
		current.UpdatedAt = now
		workspace = current
		return nil
	})

	return workspace, err
}

func (store *Store) ListActiveWorkspaces(ctx context.Context) ([]Workspace, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT
			w.id,
			w.key,
			w.name,
			w.owner_ref,
			w.default_companion_key,
			w.status,
			COALESCE(NULLIF(p.policy_json, ''), '{}') AS policy_json,
			w.created_at,
			w.updated_at
		FROM workspaces w
		LEFT JOIN workspace_policies p ON p.workspace_id = w.id
		WHERE w.status = 'active'
		ORDER BY w.key ASC, w.id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var workspaces []Workspace
	for rows.Next() {
		workspace, err := scanWorkspace(rows)
		if err != nil {
			return nil, err
		}
		workspaces = append(workspaces, workspace)
	}

	return workspaces, rows.Err()
}

func (store *Store) GetProject(ctx context.Context, projectID int64) (Project, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT id, key, name, scope, git_root, default_branch, github_repo, manifest_path, created_at, updated_at
		FROM projects
		WHERE id = ?
	`, projectID)
	return scanProject(row)
}

func (store *Store) GetProjectByKey(ctx context.Context, key string) (Project, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT id, key, name, scope, git_root, default_branch, github_repo, manifest_path, created_at, updated_at
		FROM projects
		WHERE key = ?
	`, key)
	return scanProject(row)
}

func (store *Store) ListExternalIssues(ctx context.Context, params ListExternalIssuesParams) ([]ExternalIssue, error) {
	query := `
		SELECT id, project_id, provider, repo, number, title, body_hash, url, state, labels_json, sync_status, sync_cursor, acceptance_criteria_json, last_synced_at, created_at, updated_at
		FROM external_issues
		WHERE 1 = 1
	`
	args := make([]any, 0, 3)
	if params.ProjectID != nil {
		query += " AND project_id = ?"
		args = append(args, *params.ProjectID)
	}
	if params.Repo != "" {
		query += " AND repo = ?"
		args = append(args, params.Repo)
	}
	if params.SyncStatus != "" {
		query += " AND sync_status = ?"
		args = append(args, params.SyncStatus)
	}
	query += " ORDER BY repo ASC, number ASC, id ASC"

	rows, err := store.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	issues := make([]ExternalIssue, 0)
	for rows.Next() {
		issue, err := scanExternalIssue(rows)
		if err != nil {
			return nil, err
		}
		issues = append(issues, issue)
	}
	return issues, rows.Err()
}

func (store *Store) GetInitiativeByKey(ctx context.Context, workspaceID int64, key string) (Initiative, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT id, workspace_id, key, title, kind, status, summary, owner_companion_id, linked_project_id, created_at, updated_at
		FROM initiatives
		WHERE workspace_id = ? AND key = ?
	`, workspaceID, key)
	return scanInitiative(row)
}

func (store *Store) GetInitiativeByID(ctx context.Context, initiativeID int64) (Initiative, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT id, workspace_id, key, title, kind, status, summary, owner_companion_id, linked_project_id, created_at, updated_at
		FROM initiatives
		WHERE id = ?
	`, initiativeID)
	return scanInitiative(row)
}

func (store *Store) ListInitiativesByWorkspace(ctx context.Context, workspaceID int64) ([]Initiative, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT id, workspace_id, key, title, kind, status, summary, owner_companion_id, linked_project_id, created_at, updated_at
		FROM initiatives
		WHERE workspace_id = ?
		ORDER BY id ASC
	`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var initiatives []Initiative
	for rows.Next() {
		record, err := scanInitiative(rows)
		if err != nil {
			return nil, err
		}
		initiatives = append(initiatives, record)
	}

	return initiatives, rows.Err()
}

func (store *Store) UpdateInitiativeStatus(ctx context.Context, params UpdateInitiativeStatusParams) (Initiative, error) {
	now := store.now()
	var initiative Initiative

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
			UPDATE initiatives
			SET status = ?, updated_at = ?
			WHERE id = ?
		`, params.Status, formatTime(now), params.InitiativeID); err != nil {
			return err
		}

		record, err := scanInitiative(tx.QueryRowContext(ctx, `
			SELECT id, workspace_id, key, title, kind, status, summary, owner_companion_id, linked_project_id, created_at, updated_at
			FROM initiatives
			WHERE id = ?
		`, params.InitiativeID))
		if err != nil {
			return err
		}

		initiative = record
		return nil
	})

	return initiative, err
}

func (store *Store) CreateDelegation(ctx context.Context, params CreateDelegationParams) (Delegation, error) {
	delegations, err := store.CreateDelegations(ctx, []CreateDelegationParams{params})
	if err != nil {
		return Delegation{}, err
	}
	return delegations[0], nil
}

func (store *Store) CreateDelegations(ctx context.Context, params []CreateDelegationParams) ([]Delegation, error) {
	if len(params) == 0 {
		return nil, nil
	}

	now := store.now()
	delegations := make([]Delegation, 0, len(params))
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		for _, param := range params {
			record, err := store.createDelegationTx(ctx, tx, param, now)
			if err != nil {
				return err
			}
			delegations = append(delegations, record)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return delegations, nil
}

func (store *Store) MaterializeDelegationBatch(ctx context.Context, params MaterializeDelegationBatchParams) ([]Delegation, bool, error) {
	if params.ParentTaskID <= 0 {
		return nil, false, fmt.Errorf("parent task is required")
	}
	if len(params.Delegations) == 0 {
		return nil, false, nil
	}
	if err := validateDelegationBatchMaterializationParams(params); err != nil {
		return nil, false, err
	}

	now := store.now()
	var (
		delegations []Delegation
		reused      bool
	)
	err := store.withImmediateTx(ctx, func(tx migrationExecutor) error {
		existing, err := store.listDelegationsQuery(ctx, tx, ListDelegationsParams{ParentTaskID: &params.ParentTaskID})
		if err != nil {
			return err
		}
		if len(existing) > 0 {
			if !delegationBatchMatchesCreateParams(existing, params.Delegations) {
				return fmt.Errorf("%w: parent task %d already has a different delegation batch", ErrDelegationMaterializationConflict, params.ParentTaskID)
			}
			delegations = existing
			reused = true
			return nil
		}

		delegations = make([]Delegation, 0, len(params.Delegations))
		for _, param := range params.Delegations {
			record, err := store.createDelegationTx(ctx, tx, param, now)
			if err != nil {
				return err
			}
			delegations = append(delegations, record)
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return delegations, reused, nil
}

func validateDelegationBatchMaterializationParams(params MaterializeDelegationBatchParams) error {
	seen := make(map[string]struct{}, len(params.Delegations))
	for _, delegation := range params.Delegations {
		if delegation.ParentTaskID != params.ParentTaskID {
			return fmt.Errorf("delegation parent task %d does not match materialization parent task %d", delegation.ParentTaskID, params.ParentTaskID)
		}
		delegationKey := strings.TrimSpace(delegation.DelegationKey)
		if delegationKey == "" {
			return fmt.Errorf("delegation key is required")
		}
		if _, ok := seen[delegationKey]; ok {
			return fmt.Errorf("%w: duplicate delegation key %q", ErrDelegationMaterializationConflict, delegationKey)
		}
		seen[delegationKey] = struct{}{}
		if _, err := normalizeDelegationJSON(delegation.DetailsJSON); err != nil {
			return fmt.Errorf("invalid delegation details JSON: %w", err)
		}
	}
	return nil
}

func delegationBatchMatchesCreateParams(existing []Delegation, expected []CreateDelegationParams) bool {
	if len(existing) != len(expected) {
		return false
	}
	expectedByKey := make(map[string]CreateDelegationParams, len(expected))
	for _, param := range expected {
		expectedByKey[strings.TrimSpace(param.DelegationKey)] = param
	}
	for _, delegation := range existing {
		param, ok := expectedByKey[strings.TrimSpace(delegation.DelegationKey)]
		if !ok {
			return false
		}
		expectedDetails, err := normalizeDelegationJSON(param.DetailsJSON)
		if err != nil {
			return false
		}
		if delegation.ParentTaskID != param.ParentTaskID ||
			delegation.ProjectID != param.ProjectID ||
			strings.TrimSpace(delegation.Scope) != strings.TrimSpace(param.Scope) ||
			strings.TrimSpace(delegation.Role) != strings.TrimSpace(param.Role) ||
			strings.TrimSpace(delegation.ActionClass) != strings.TrimSpace(param.ActionClass) ||
			strings.TrimSpace(delegation.ActionKey) != strings.TrimSpace(param.ActionKey) ||
			strings.TrimSpace(delegation.MutationMode) != strings.TrimSpace(param.MutationMode) ||
			strings.TrimSpace(delegation.ConvergenceMode) != strings.TrimSpace(param.ConvergenceMode) ||
			strings.TrimSpace(delegation.ArtifactTarget) != strings.TrimSpace(param.ArtifactTarget) ||
			strings.TrimSpace(delegation.Executor) != strings.TrimSpace(param.Executor) ||
			strings.TrimSpace(delegation.BranchName) != strings.TrimSpace(param.BranchName) ||
			strings.TrimSpace(delegation.DetailsJSON) != expectedDetails {
			return false
		}
	}
	return true
}

func (store *Store) createDelegationTx(ctx context.Context, tx migrationExecutor, params CreateDelegationParams, now time.Time) (Delegation, error) {
	detailsJSON, err := normalizeDelegationJSON(params.DetailsJSON)
	if err != nil {
		return Delegation{}, fmt.Errorf("invalid delegation details JSON: %w", err)
	}
	status := strings.TrimSpace(params.Status)
	if status == "" {
		status = "queued"
	}

	result, err := tx.ExecContext(ctx, `
			INSERT INTO delegations (
				parent_task_id,
				parent_run_id,
				project_id,
				scope,
				delegation_key,
				role,
				action_class,
				action_key,
				mutation_mode,
				status,
				convergence_mode,
				artifact_target,
				executor,
				child_task_id,
				child_run_id,
				worktree_lease_id,
				branch_name,
				details_json,
				created_at,
				updated_at
			)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, NULL, ?, ?, ?, ?, ?)
		`,
		params.ParentTaskID,
		nullInt64(params.ParentRunID),
		params.ProjectID,
		params.Scope,
		params.DelegationKey,
		params.Role,
		params.ActionClass,
		params.ActionKey,
		params.MutationMode,
		status,
		params.ConvergenceMode,
		params.ArtifactTarget,
		params.Executor,
		nullInt64(params.WorktreeLeaseID),
		params.BranchName,
		detailsJSON,
		formatTime(now),
		formatTime(now),
	)
	if err != nil {
		return Delegation{}, err
	}

	delegationID, err := result.LastInsertId()
	if err != nil {
		return Delegation{}, err
	}
	delegation, err := store.getDelegationQuery(ctx, tx, delegationID)
	if err != nil {
		return Delegation{}, err
	}
	if err := appendDelegationEventTx(ctx, tx, delegation, runtimeevents.EventDelegationCreated, runtimeevents.DelegationCreatedPayload{
		DelegationID:    delegation.ID,
		ParentTaskID:    delegation.ParentTaskID,
		ParentRunID:     delegation.ParentRunID,
		DelegationKey:   delegation.DelegationKey,
		Role:            delegation.Role,
		ActionClass:     delegation.ActionClass,
		ActionKey:       delegation.ActionKey,
		MutationMode:    delegation.MutationMode,
		Status:          delegation.Status,
		ConvergenceMode: delegation.ConvergenceMode,
		ArtifactTarget:  delegation.ArtifactTarget,
		Executor:        delegation.Executor,
	}, now); err != nil {
		return Delegation{}, err
	}
	return delegation, nil
}

func (store *Store) GetDelegation(ctx context.Context, delegationID int64) (Delegation, error) {
	return store.getDelegationQuery(ctx, store.db, delegationID)
}

func (store *Store) ListDelegations(ctx context.Context, params ListDelegationsParams) ([]Delegation, error) {
	return store.listDelegationsQuery(ctx, store.db, params)
}

func (store *Store) listDelegationsQuery(ctx context.Context, queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, params ListDelegationsParams) ([]Delegation, error) {
	query := `
		SELECT
			id,
			parent_task_id,
			parent_run_id,
			project_id,
			scope,
			delegation_key,
			role,
			action_class,
			action_key,
			mutation_mode,
			status,
			convergence_mode,
			artifact_target,
			executor,
			child_task_id,
			child_run_id,
			worktree_lease_id,
			branch_name,
			details_json,
			created_at,
			updated_at
		FROM delegations
		WHERE 1 = 1
	`
	args := make([]any, 0, 6)
	if params.ProjectID != nil {
		query += ` AND project_id = ?`
		args = append(args, *params.ProjectID)
	}
	if params.ParentTaskID != nil {
		query += ` AND parent_task_id = ?`
		args = append(args, *params.ParentTaskID)
	}
	if params.ChildTaskID != nil {
		query += ` AND child_task_id = ?`
		args = append(args, *params.ChildTaskID)
	}
	if params.WorktreeLeaseID != nil {
		query += ` AND worktree_lease_id = ?`
		args = append(args, *params.WorktreeLeaseID)
	}
	if status := strings.TrimSpace(params.Status); status != "" {
		query += ` AND status = ?`
		args = append(args, status)
	}
	if delegationKey := strings.TrimSpace(params.DelegationKey); delegationKey != "" {
		query += ` AND delegation_key = ?`
		args = append(args, delegationKey)
	}
	query += ` ORDER BY id ASC`

	rows, err := queryer.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var delegations []Delegation
	for rows.Next() {
		record, err := scanDelegation(rows)
		if err != nil {
			return nil, err
		}
		delegations = append(delegations, record)
	}
	return delegations, rows.Err()
}

func (store *Store) UpdateDelegationStatus(ctx context.Context, params UpdateDelegationStatusParams) (Delegation, error) {
	now := store.now()
	var delegation Delegation

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		previous, err := store.getDelegationTx(ctx, tx, params.DelegationID)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE delegations
			SET status = ?, updated_at = ?
			WHERE id = ?
		`, params.Status, formatTime(now), params.DelegationID); err != nil {
			return err
		}

		record, err := store.getDelegationTx(ctx, tx, params.DelegationID)
		if err != nil {
			return err
		}
		delegation = record
		return appendDelegationEventTx(ctx, tx, record, runtimeevents.EventDelegationStatusChanged, runtimeevents.DelegationStatusChangedPayload{
			DelegationID:   record.ID,
			ParentTaskID:   record.ParentTaskID,
			ParentRunID:    record.ParentRunID,
			ChildTaskID:    record.ChildTaskID,
			ChildRunID:     record.ChildRunID,
			PreviousStatus: previous.Status,
			Status:         record.Status,
		}, now)
	})

	return delegation, err
}

func (store *Store) AttachDelegationChildTask(ctx context.Context, params AttachDelegationChildTaskParams) (Delegation, error) {
	now := store.now()
	var delegation Delegation

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
			UPDATE delegations
			SET child_task_id = ?, child_run_id = ?, updated_at = ?
			WHERE id = ?
		`, params.ChildTaskID, nullInt64(params.ChildRunID), formatTime(now), params.DelegationID); err != nil {
			return err
		}

		record, err := store.getDelegationTx(ctx, tx, params.DelegationID)
		if err != nil {
			return err
		}
		delegation = record
		return appendDelegationEventTx(ctx, tx, record, runtimeevents.EventDelegationChildAttached, runtimeevents.DelegationChildAttachedPayload{
			DelegationID: record.ID,
			ParentTaskID: record.ParentTaskID,
			ParentRunID:  record.ParentRunID,
			ChildTaskID:  record.ChildTaskID,
			ChildRunID:   record.ChildRunID,
		}, now)
	})

	return delegation, err
}

func (store *Store) AttachDelegationWorktree(ctx context.Context, params AttachDelegationWorktreeParams) (Delegation, error) {
	now := store.now()
	var delegation Delegation

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
			UPDATE delegations
			SET worktree_lease_id = ?, branch_name = ?, updated_at = ?
			WHERE id = ?
		`, nullInt64(params.WorktreeLeaseID), params.BranchName, formatTime(now), params.DelegationID); err != nil {
			return err
		}

		record, err := store.getDelegationTx(ctx, tx, params.DelegationID)
		if err != nil {
			return err
		}
		delegation = record
		return nil
	})

	return delegation, err
}

func (store *Store) CreateDelegationArtifact(ctx context.Context, params CreateDelegationArtifactParams) (DelegationArtifact, error) {
	now := store.now()
	var artifact DelegationArtifact

	detailsJSON, err := normalizeDelegationJSON(params.DetailsJSON)
	if err != nil {
		return DelegationArtifact{}, fmt.Errorf("invalid delegation artifact details JSON: %w", err)
	}

	err = store.withTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			INSERT INTO delegation_artifacts (
				delegation_id,
				artifact_type,
				summary,
				details_json,
				created_at
			)
			VALUES (?, ?, ?, ?, ?)
		`,
			params.DelegationID,
			params.ArtifactType,
			params.Summary,
			detailsJSON,
			formatTime(now),
		)
		if err != nil {
			return err
		}

		artifactID, err := result.LastInsertId()
		if err != nil {
			return err
		}

		record, err := scanDelegationArtifact(tx.QueryRowContext(ctx, `
			SELECT id, delegation_id, artifact_type, summary, details_json, created_at
			FROM delegation_artifacts
			WHERE id = ?
		`, artifactID))
		if err != nil {
			return err
		}
		artifact = record
		delegation, err := store.getDelegationTx(ctx, tx, params.DelegationID)
		if err != nil {
			return err
		}
		return appendDelegationEventTx(ctx, tx, delegation, runtimeevents.EventDelegationArtifactRecorded, runtimeevents.DelegationArtifactRecordedPayload{
			DelegationID: delegation.ID,
			ParentTaskID: delegation.ParentTaskID,
			ParentRunID:  delegation.ParentRunID,
			ChildTaskID:  delegation.ChildTaskID,
			ChildRunID:   delegation.ChildRunID,
			ArtifactID:   artifact.ID,
			ArtifactType: artifact.ArtifactType,
			Summary:      artifact.Summary,
		}, now)
	})

	return artifact, err
}

func (store *Store) ListDelegationArtifacts(ctx context.Context, params ListDelegationArtifactsParams) ([]DelegationArtifact, error) {
	query := `
		SELECT
			id,
			delegation_id,
			artifact_type,
			summary,
			details_json,
			created_at
		FROM delegation_artifacts
		WHERE delegation_id = ?
	`
	args := []any{params.DelegationID}
	if artifactType := strings.TrimSpace(params.ArtifactType); artifactType != "" {
		query += ` AND artifact_type = ?`
		args = append(args, artifactType)
	}
	query += ` ORDER BY id ASC`

	rows, err := store.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var artifacts []DelegationArtifact
	for rows.Next() {
		record, err := scanDelegationArtifact(rows)
		if err != nil {
			return nil, err
		}
		artifacts = append(artifacts, record)
	}
	return artifacts, rows.Err()
}

func (store *Store) RecordDelegationRetryEvent(ctx context.Context, params RecordDelegationRetryEventParams) error {
	now := store.now()
	return store.withTx(ctx, func(tx *sql.Tx) error {
		delegation, err := store.getDelegationTx(ctx, tx, params.DelegationID)
		if err != nil {
			return err
		}
		return appendDelegationEventTx(ctx, tx, delegation, params.EventType, runtimeevents.DelegationRetryPayload{
			DelegationID:   delegation.ID,
			ParentTaskID:   delegation.ParentTaskID,
			ParentRunID:    delegation.ParentRunID,
			ChildTaskID:    delegation.ChildTaskID,
			ChildRunID:     delegation.ChildRunID,
			PreviousStatus: delegation.Status,
			Status:         delegation.Status,
			Reason:         strings.TrimSpace(params.Reason),
		}, now)
	})
}

func (store *Store) RecordDelegationReuseEvent(ctx context.Context, params RecordDelegationReuseEventParams) error {
	now := store.now()
	return store.withTx(ctx, func(tx *sql.Tx) error {
		delegation, err := store.getDelegationTx(ctx, tx, params.DelegationID)
		if err != nil {
			return err
		}
		return appendDelegationEventTx(ctx, tx, delegation, runtimeevents.EventDelegationCreateReused, runtimeevents.DelegationCreateReusedPayload{
			DelegationID:  delegation.ID,
			ParentTaskID:  delegation.ParentTaskID,
			ParentRunID:   delegation.ParentRunID,
			ChildTaskID:   delegation.ChildTaskID,
			ChildRunID:    delegation.ChildRunID,
			DelegationKey: delegation.DelegationKey,
			Role:          delegation.Role,
			Status:        delegation.Status,
			Reason:        strings.TrimSpace(params.Reason),
		}, now)
	})
}

func (store *Store) GetCompanionByKey(ctx context.Context, workspaceID int64, key string) (Companion, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT
			id,
			workspace_id,
			key,
			title,
			kind,
			charter,
			status,
			initiative_scope_json,
			tool_policy_json,
			memory_policy_json,
			planning_policy_json,
			display_name,
			icon,
			color,
			created_at,
			updated_at
		FROM companions
		WHERE workspace_id = ? AND key = ?
	`, workspaceID, key)
	return scanCompanion(row)
}

func (store *Store) GetCompanionByID(ctx context.Context, companionID int64) (Companion, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT
			id,
			workspace_id,
			key,
			title,
			kind,
			charter,
			status,
			initiative_scope_json,
			tool_policy_json,
			memory_policy_json,
			planning_policy_json,
			display_name,
			icon,
			color,
			created_at,
			updated_at
		FROM companions
		WHERE id = ?
	`, companionID)
	return scanCompanion(row)
}

func (store *Store) getDelegationTx(ctx context.Context, tx *sql.Tx, delegationID int64) (Delegation, error) {
	return store.getDelegationQuery(ctx, tx, delegationID)
}

func (store *Store) getDelegationQuery(ctx context.Context, queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, delegationID int64) (Delegation, error) {
	return scanDelegation(queryer.QueryRowContext(ctx, `
		SELECT
			id,
			parent_task_id,
			parent_run_id,
			project_id,
			scope,
			delegation_key,
			role,
			action_class,
			action_key,
			mutation_mode,
			status,
			convergence_mode,
			artifact_target,
			executor,
			child_task_id,
			child_run_id,
			worktree_lease_id,
			branch_name,
			details_json,
			created_at,
			updated_at
		FROM delegations
		WHERE id = ?
	`, delegationID))
}

func (store *Store) ListCompanionsByWorkspace(ctx context.Context, params ListCompanionsParams) ([]Companion, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT
			id,
			workspace_id,
			key,
			title,
			kind,
			charter,
			status,
			initiative_scope_json,
			tool_policy_json,
			memory_policy_json,
			planning_policy_json,
			display_name,
			icon,
			color,
			created_at,
			updated_at
		FROM companions
		WHERE workspace_id = ?
		ORDER BY id ASC
	`, params.WorkspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var companions []Companion
	for rows.Next() {
		record, err := scanCompanion(rows)
		if err != nil {
			return nil, err
		}
		companions = append(companions, record)
	}

	return companions, rows.Err()
}

func (store *Store) GetRun(ctx context.Context, runID int64) (Run, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT id, task_id, executor, status, attempt, started_at, finished_at, summary, terminal_reason, artifacts_json
		FROM runs
		WHERE id = ?
	`, runID)
	return scanRun(row)
}

func (store *Store) RecordRunArtifact(ctx context.Context, params RecordRunArtifactParams) (RunArtifact, error) {
	now := store.now()
	params.ArtifactType = strings.TrimSpace(params.ArtifactType)
	params.Summary = strings.TrimSpace(params.Summary)
	params.DetailsJSON = normalizeDetailsJSON(params.DetailsJSON)

	var artifact RunArtifact
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		if _, _, err := store.getRunWithTaskTx(ctx, tx, params.RunID); err != nil {
			return err
		}

		result, err := tx.ExecContext(ctx, `
			INSERT INTO run_artifacts (run_id, artifact_type, summary, details_json, created_at)
			VALUES (?, ?, ?, ?, ?)
		`,
			params.RunID,
			params.ArtifactType,
			params.Summary,
			params.DetailsJSON,
			formatTime(now),
		)
		if err != nil {
			return err
		}

		artifactID, err := result.LastInsertId()
		if err != nil {
			return err
		}

		artifact = RunArtifact{
			ID:           artifactID,
			RunID:        params.RunID,
			ArtifactType: params.ArtifactType,
			Summary:      params.Summary,
			DetailsJSON:  params.DetailsJSON,
			CreatedAt:    now,
		}
		return nil
	})

	return artifact, err
}

func (store *Store) ListRunArtifacts(ctx context.Context, params ListRunArtifactsParams) ([]RunArtifact, error) {
	query := `
		SELECT id, run_id, artifact_type, summary, details_json, created_at
		FROM run_artifacts
		WHERE run_id = ?
	`
	args := []any{params.RunID}
	if strings.TrimSpace(params.ArtifactType) != "" {
		query += ` AND artifact_type = ?`
		args = append(args, strings.TrimSpace(params.ArtifactType))
	}
	query += ` ORDER BY id ASC`

	rows, err := store.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var artifacts []RunArtifact
	for rows.Next() {
		artifact, err := scanRunArtifact(rows)
		if err != nil {
			return nil, err
		}
		artifacts = append(artifacts, artifact)
	}

	return artifacts, rows.Err()
}

func (store *Store) ListRunsByStatus(ctx context.Context, status string) ([]Run, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT id, task_id, executor, status, attempt, started_at, finished_at, summary, terminal_reason, artifacts_json
		FROM runs
		WHERE status = ?
		ORDER BY started_at ASC, id ASC
	`, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var runs []Run
	for rows.Next() {
		run, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}

	return runs, rows.Err()
}

func (store *Store) GetApproval(ctx context.Context, approvalID int64) (Approval, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT id, task_id, run_id, status, requested_at, resolved_at, decision_by, reason, policy_snapshot_hash, runtime_snapshot_hash
		FROM approvals
		WHERE id = ?
	`, approvalID)
	return scanApproval(row)
}

func (store *Store) GetLatestTaskApproval(ctx context.Context, taskID int64) (Approval, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT id, task_id, run_id, status, requested_at, resolved_at, decision_by, reason, policy_snapshot_hash, runtime_snapshot_hash
		FROM approvals
		WHERE task_id = ?
		ORDER BY id DESC
		LIMIT 1
	`, taskID)
	return scanApproval(row)
}

func (store *Store) GetBrowserMutationRequestByApproval(ctx context.Context, approvalID int64) (BrowserMutationRequest, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT id, approval_id, task_id, action_kind, allowed_domains_json, start_url, browser_session_id, payload_json, payload_hash, created_at
		FROM browser_mutation_requests
		WHERE approval_id = ?
	`, approvalID)
	return scanBrowserMutationRequest(row)
}

func (store *Store) GetIncident(ctx context.Context, incidentID int64) (Incident, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT id, run_id, severity, status, summary, details_json, opened_at, updated_at
		FROM incidents
		WHERE id = ?
	`, incidentID)
	return scanIncident(row)
}

func (store *Store) GetRecovery(ctx context.Context, recoveryID int64) (Recovery, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT id, incident_id, run_id, status, strategy, details_json, started_at, finished_at, updated_at
		FROM recoveries
		WHERE id = ?
	`, recoveryID)
	return scanRecovery(row)
}

func (store *Store) GetContextPacket(ctx context.Context, packetID int64) (ContextPacket, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT
			id,
			task_id,
			run_id,
			packet_kind,
			packet_scope,
			trigger,
			checkpoint_key,
			supersedes_packet_id,
			status,
			summary,
			payload_json,
			created_at
		FROM context_packets
		WHERE id = ?
	`, packetID)
	return scanContextPacket(row)
}

func (store *Store) ListContextPackets(ctx context.Context, params ListContextPacketsParams) ([]ContextPacket, error) {
	query := `
		SELECT
			id,
			task_id,
			run_id,
			packet_kind,
			packet_scope,
			trigger,
			checkpoint_key,
			supersedes_packet_id,
			status,
			summary,
			payload_json,
			created_at
		FROM context_packets
		WHERE 1 = 1
	`
	var args []any
	if params.TaskID != nil {
		query += ` AND task_id = ?`
		args = append(args, *params.TaskID)
	}
	if params.RunID != nil {
		query += ` AND run_id = ?`
		args = append(args, *params.RunID)
	}
	if params.PacketKind != "" {
		query += ` AND packet_kind = ?`
		args = append(args, params.PacketKind)
	}
	if params.PacketScope != "" {
		query += ` AND packet_scope = ?`
		args = append(args, params.PacketScope)
	}
	if params.Status != "" {
		query += ` AND status = ?`
		args = append(args, params.Status)
	}
	query += ` ORDER BY id ASC`

	rows, err := store.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var packets []ContextPacket
	for rows.Next() {
		packet, err := scanContextPacket(rows)
		if err != nil {
			return nil, err
		}
		packets = append(packets, packet)
	}

	return packets, rows.Err()
}

func (store *Store) GetLatestTaskWakePacket(ctx context.Context, projectID int64, taskID int64) (ContextPacket, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT
			cp.id,
			cp.task_id,
			cp.run_id,
			cp.packet_kind,
			cp.packet_scope,
			cp.trigger,
			cp.checkpoint_key,
			cp.supersedes_packet_id,
			cp.status,
			cp.summary,
			cp.payload_json,
			cp.created_at
		FROM context_packets cp
		JOIN tasks t ON t.id = cp.task_id
		WHERE t.project_id = ?
		  AND cp.task_id = ?
		  AND cp.packet_scope = 'task_wake_packet'
		  AND cp.status IN ('active', 'sealed')
		ORDER BY cp.id DESC
		LIMIT 1
	`, projectID, taskID)
	return scanContextPacket(row)
}

func (store *Store) GetLatestActiveTaskWakePacket(ctx context.Context, projectID int64, taskID int64) (ContextPacket, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT
			cp.id,
			cp.task_id,
			cp.run_id,
			cp.packet_kind,
			cp.packet_scope,
			cp.trigger,
			cp.checkpoint_key,
			cp.supersedes_packet_id,
			cp.status,
			cp.summary,
			cp.payload_json,
			cp.created_at
		FROM context_packets cp
		JOIN tasks t ON t.id = cp.task_id
		WHERE t.project_id = ?
		  AND cp.task_id = ?
		  AND cp.packet_scope = 'task_wake_packet'
		  AND cp.status = 'active'
		ORDER BY cp.id DESC
		LIMIT 1
	`, projectID, taskID)
	return scanContextPacket(row)
}

func (store *Store) UpdateContextPacketStatus(ctx context.Context, params UpdateContextPacketStatusParams) (ContextPacket, error) {
	var packet ContextPacket

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		current, err := store.getContextPacketTx(ctx, tx, params.PacketID)
		if err != nil {
			return err
		}
		if current.Status == params.Status {
			packet = current
			return nil
		}
		summary := current.Summary
		if params.Summary != "" {
			summary = params.Summary
		}
		payloadJSON := current.PayloadJSON
		if params.PayloadJSON != "" {
			payloadJSON = params.PayloadJSON
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE context_packets
			SET status = ?, summary = ?, payload_json = ?
			WHERE id = ?
		`, params.Status, summary, payloadJSON, params.PacketID); err != nil {
			return err
		}
		current.Status = params.Status
		current.Summary = summary
		current.PayloadJSON = payloadJSON
		packet = current
		return nil
	})
	if err != nil {
		return ContextPacket{}, err
	}
	return packet, nil
}

func (store *Store) ReviewContextPacket(ctx context.Context, params ReviewContextPacketParams) (ReviewContextPacketResult, error) {
	now := store.now()
	var result ReviewContextPacketResult

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		var err error
		result, err = store.reviewContextPacketTx(ctx, tx, params, now)
		return err
	})
	if err != nil {
		return ReviewContextPacketResult{}, err
	}
	return result, nil
}

func (store *Store) ReviewContextPacketAndRecordMemorySummary(ctx context.Context, params ReviewContextPacketAndRecordMemorySummaryParams) (ReviewContextPacketAndRecordMemorySummaryResult, error) {
	now := store.now()
	var result ReviewContextPacketAndRecordMemorySummaryResult

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		review, err := store.reviewContextPacketTx(ctx, tx, params.Review, now)
		if err != nil {
			return err
		}
		result.Review = review

		if params.SourceContextPacketID <= 0 {
			return fmt.Errorf("source context packet id is required")
		}
		if review.Packet.ID != params.SourceContextPacketID {
			return fmt.Errorf("source context packet id %d does not match reviewed packet %d", params.SourceContextPacketID, review.Packet.ID)
		}
		if strings.ToLower(strings.TrimSpace(params.Review.Decision)) != "accept" || review.Packet.Status != "active" {
			return nil
		}
		if err := store.validateAcceptedContextPacketMemorySourceTx(ctx, tx, params.SourceContextPacketID, params.Memory); err != nil {
			return err
		}
		memory, err := store.recordContextPacketMemorySummaryTx(ctx, tx, params.Memory, params.SourceContextPacketID, now)
		if err != nil {
			return err
		}
		result.Memory = &memory
		return nil
	})
	if err != nil {
		return ReviewContextPacketAndRecordMemorySummaryResult{}, err
	}
	return result, nil
}

func (store *Store) RecordMemorySummaryForAcceptedContextPacket(ctx context.Context, sourceContextPacketID int64, params RecordMemorySummaryParams) (MemorySummary, error) {
	now := store.now()
	var summary MemorySummary

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		if err := store.validateAcceptedContextPacketMemorySourceTx(ctx, tx, sourceContextPacketID, params); err != nil {
			return err
		}
		recorded, err := store.recordContextPacketMemorySummaryTx(ctx, tx, params, sourceContextPacketID, now)
		if err != nil {
			return err
		}
		summary = recorded
		return nil
	})
	if err != nil {
		return MemorySummary{}, err
	}
	return summary, nil
}

func (store *Store) reviewContextPacketTx(ctx context.Context, tx *sql.Tx, params ReviewContextPacketParams, now time.Time) (ReviewContextPacketResult, error) {
	reviewedBy := strings.TrimSpace(params.ReviewedBy)
	if reviewedBy == "" {
		reviewedBy = "operator"
	}
	decision := strings.TrimSpace(params.Decision)
	if decision == "" {
		decision = params.Status
	}
	current, err := store.getContextPacketTx(ctx, tx, params.PacketID)
	if err != nil {
		return ReviewContextPacketResult{}, err
	}
	previousStatus := current.Status
	repeated := current.Status == params.Status

	summary := current.Summary
	if strings.TrimSpace(params.Summary) != "" {
		summary = params.Summary
	}
	payloadJSON := current.PayloadJSON
	if strings.TrimSpace(params.PayloadJSON) != "" {
		payloadJSON = params.PayloadJSON
	}

	if !repeated || summary != current.Summary || payloadJSON != current.PayloadJSON {
		if _, err := tx.ExecContext(ctx, `
			UPDATE context_packets
			SET status = ?, summary = ?, payload_json = ?
			WHERE id = ?
		`, params.Status, summary, payloadJSON, params.PacketID); err != nil {
			return ReviewContextPacketResult{}, err
		}
		current.Status = params.Status
		current.Summary = summary
		current.PayloadJSON = payloadJSON
	}

	contextRow, err := store.contextPacketContextTx(ctx, tx, current.TaskID, current.RunID)
	if err != nil {
		return ReviewContextPacketResult{}, err
	}
	if err := appendEventTx(ctx, tx, eventInsert{
		StreamType: runtimeevents.StreamContextPacket,
		StreamID:   current.ID,
		EventType:  runtimeevents.EventContextPacketReviewed,
		Scope:      contextRow.Scope,
		ProjectID:  contextRow.ProjectID,
		TaskID:     current.TaskID,
		RunID:      current.RunID,
		Payload: runtimeevents.ContextPacketReviewedPayload{
			PacketID:       current.ID,
			PacketKind:     current.PacketKind,
			PacketScope:    current.PacketScope,
			Decision:       decision,
			Status:         current.Status,
			PreviousStatus: previousStatus,
			ReviewedBy:     reviewedBy,
			Reason:         params.Reason,
			Repeated:       repeated,
		},
		OccurredAt: now,
	}); err != nil {
		return ReviewContextPacketResult{}, err
	}

	return ReviewContextPacketResult{Packet: current, Repeated: repeated}, nil
}

func (store *Store) recordContextPacketMemorySummaryTx(ctx context.Context, tx *sql.Tx, params RecordMemorySummaryParams, sourceContextPacketID int64, now time.Time) (MemorySummary, error) {
	params.Scope = strings.TrimSpace(params.Scope)
	params.ScopeKey = strings.TrimSpace(params.ScopeKey)
	params.MemoryType = strings.TrimSpace(params.MemoryType)
	if params.Scope == "" {
		return MemorySummary{}, fmt.Errorf("memory summary scope is required")
	}
	if params.ScopeKey == "" {
		return MemorySummary{}, fmt.Errorf("memory summary scope key is required")
	}
	if params.MemoryType == "" {
		return MemorySummary{}, fmt.Errorf("memory summary type is required")
	}
	if _, _, _, err := store.validateProjectTaskRunLineageTx(ctx, tx, params.ProjectID, params.TaskID, params.RunID, params.Scope, params.ScopeKey, "memory summary"); err != nil {
		return MemorySummary{}, err
	}

	existingForSource, found, err := store.memorySummaryForSourceContextPacketTx(ctx, tx, sourceContextPacketID)
	if err != nil {
		return MemorySummary{}, err
	}
	if found {
		return existingForSource, nil
	}

	existing, err := store.listMemorySummariesTx(ctx, tx, params)
	if err != nil {
		return MemorySummary{}, err
	}
	for _, summary := range existing {
		if memorySummarySourceContextPacketID(summary.DetailsJSON) == sourceContextPacketID {
			return summary, nil
		}
	}

	result, err := tx.ExecContext(ctx, `
		INSERT INTO memory_summaries (
			project_id,
			source_transcript_id,
			task_id,
			run_id,
			scope,
			scope_key,
			memory_type,
			summary,
			details_json,
			created_at,
			updated_at
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		nullInt64(params.ProjectID),
		nullInt64(params.SourceTranscriptID),
		nullInt64(params.TaskID),
		nullInt64(params.RunID),
		params.Scope,
		params.ScopeKey,
		params.MemoryType,
		params.Summary,
		params.DetailsJSON,
		formatTime(now),
		formatTime(now),
	)
	if err != nil {
		return MemorySummary{}, err
	}
	summaryID, err := result.LastInsertId()
	if err != nil {
		return MemorySummary{}, err
	}
	summary := MemorySummary{
		ID:                 summaryID,
		ProjectID:          params.ProjectID,
		SourceTranscriptID: params.SourceTranscriptID,
		TaskID:             params.TaskID,
		RunID:              params.RunID,
		Scope:              params.Scope,
		ScopeKey:           params.ScopeKey,
		MemoryType:         params.MemoryType,
		Summary:            params.Summary,
		DetailsJSON:        params.DetailsJSON,
		CreatedAt:          now,
		UpdatedAt:          now,
	}

	if err := appendEventTx(ctx, tx, eventInsert{
		StreamType: runtimeevents.StreamMemorySummary,
		StreamID:   summary.ID,
		EventType:  runtimeevents.EventMemorySummaryRecorded,
		Scope:      summary.Scope,
		ProjectID:  summary.ProjectID,
		TaskID:     summary.TaskID,
		RunID:      summary.RunID,
		Payload: runtimeevents.MemorySummaryRecordedPayload{
			Scope:              summary.Scope,
			ScopeKey:           summary.ScopeKey,
			MemoryType:         summary.MemoryType,
			SourceTranscriptID: summary.SourceTranscriptID,
			TaskID:             summary.TaskID,
			RunID:              summary.RunID,
		},
		OccurredAt: now,
	}); err != nil {
		return MemorySummary{}, err
	}

	return summary, nil
}

func (store *Store) validateAcceptedContextPacketMemorySourceTx(ctx context.Context, tx *sql.Tx, packetID int64, params RecordMemorySummaryParams) error {
	packet, err := store.getContextPacketTx(ctx, tx, packetID)
	if err != nil {
		return err
	}
	if packet.PacketKind != "context_pack" || packet.PacketScope != "operator_context_pack" {
		return fmt.Errorf("context packet %d is not an operator context pack", packet.ID)
	}
	if packet.Status != "active" {
		return fmt.Errorf("knowledge memory persistence requires accepted proposal")
	}
	if packet.TaskID == nil {
		return fmt.Errorf("context pack proposal %d has no task for memory persistence", packet.ID)
	}
	task, err := store.getTaskTx(ctx, tx, *packet.TaskID)
	if err != nil {
		return err
	}
	project, err := store.getProjectTx(ctx, tx, task.ProjectID)
	if err != nil {
		return err
	}
	if params.ProjectID == nil || *params.ProjectID != project.ID {
		return fmt.Errorf("memory summary project must match context pack project %d", project.ID)
	}
	if params.TaskID == nil || *params.TaskID != task.ID {
		return fmt.Errorf("memory summary task must match context pack task %d", task.ID)
	}
	if params.RunID != nil {
		if packet.RunID == nil || *params.RunID != *packet.RunID {
			return fmt.Errorf("memory summary run does not match context pack run")
		}
	}
	if strings.TrimSpace(params.MemoryType) != "context_pack" {
		return fmt.Errorf("context pack memory summary type must be context_pack")
	}
	if strings.TrimSpace(params.Scope) != task.Scope || strings.TrimSpace(params.ScopeKey) != project.Key {
		return fmt.Errorf("context pack memory scope must match task project scope")
	}

	rows, err := tx.QueryContext(ctx, `
		SELECT payload_json
		FROM events
		WHERE stream_type = ?
		  AND stream_id = ?
		  AND event_type = ?
	`, runtimeevents.StreamContextPacket, packet.ID, runtimeevents.EventContextPacketReviewed)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var payloadJSON string
		if err := rows.Scan(&payloadJSON); err != nil {
			return err
		}
		var payload runtimeevents.ContextPacketReviewedPayload
		if err := json.Unmarshal([]byte(payloadJSON), &payload); err != nil {
			return err
		}
		if payload.Decision == "accept" && payload.Status == "active" {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return fmt.Errorf("knowledge memory persistence requires accepted proposal")
}

func (store *Store) memorySummaryForSourceContextPacketTx(ctx context.Context, tx *sql.Tx, sourceContextPacketID int64) (MemorySummary, bool, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT
			id,
			project_id,
			source_transcript_id,
			task_id,
			run_id,
			scope,
			scope_key,
			memory_type,
			summary,
			details_json,
			created_at,
			updated_at
		FROM memory_summaries
		ORDER BY id ASC
	`)
	if err != nil {
		return MemorySummary{}, false, err
	}
	defer rows.Close()
	for rows.Next() {
		summary, err := scanMemorySummary(rows)
		if err != nil {
			return MemorySummary{}, false, err
		}
		if memorySummarySourceContextPacketID(summary.DetailsJSON) == sourceContextPacketID {
			return summary, true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return MemorySummary{}, false, err
	}
	return MemorySummary{}, false, nil
}

func memorySummarySourceContextPacketID(detailsJSON string) int64 {
	var details map[string]any
	if err := json.Unmarshal([]byte(detailsJSON), &details); err != nil {
		return 0
	}
	switch value := details["source_context_pack_id"].(type) {
	case float64:
		return int64(value)
	case int64:
		return value
	case int:
		return int64(value)
	case string:
		var parsed int64
		if _, err := fmt.Sscan(value, &parsed); err == nil {
			return parsed
		}
	}
	return 0
}

func (store *Store) CreateWorktreeLease(ctx context.Context, params CreateWorktreeLeaseParams) (WorktreeLease, error) {
	now := store.now()
	var lease WorktreeLease
	state := params.State
	if state == "" {
		state = "active"
	}

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			INSERT INTO worktree_leases (
				project_id,
				task_id,
				run_id,
				mode,
				branch_name,
				worktree_path,
				repo_root,
				state,
				heartbeat_at,
				released_at,
				cleaned_up_at,
				created_at,
				updated_at
			)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, NULL, ?, ?)
		`,
			params.ProjectID,
			params.TaskID,
			params.RunID,
			params.Mode,
			params.BranchName,
			params.WorktreePath,
			params.RepoRoot,
			state,
			formatTime(now),
			formatTime(now),
			formatTime(now),
		)
		if err != nil {
			return mapWorktreeLeaseError(err)
		}

		leaseID, err := result.LastInsertId()
		if err != nil {
			return err
		}

		lease = WorktreeLease{
			ID:           leaseID,
			ProjectID:    params.ProjectID,
			TaskID:       params.TaskID,
			RunID:        params.RunID,
			Mode:         params.Mode,
			BranchName:   params.BranchName,
			WorktreePath: params.WorktreePath,
			RepoRoot:     params.RepoRoot,
			State:        state,
			HeartbeatAt:  now,
			CreatedAt:    now,
			UpdatedAt:    now,
		}

		return nil
	})

	return lease, err
}

func (store *Store) HeartbeatWorktreeLease(ctx context.Context, leaseID int64) (WorktreeLease, error) {
	now := store.now()
	if _, err := store.db.ExecContext(ctx, `
		UPDATE worktree_leases
		SET heartbeat_at = ?, updated_at = ?
		WHERE id = ?
	`, formatTime(now), formatTime(now), leaseID); err != nil {
		return WorktreeLease{}, err
	}

	return store.GetWorktreeLease(ctx, leaseID)
}

func (store *Store) ReleaseWorktreeLease(ctx context.Context, params ReleaseWorktreeLeaseParams) (WorktreeLease, error) {
	now := store.now()
	state := params.State
	if state == "" {
		state = "released"
	}

	if _, err := store.db.ExecContext(ctx, `
		UPDATE worktree_leases
		SET state = ?, released_at = ?, updated_at = ?
		WHERE id = ?
	`, state, formatTime(now), formatTime(now), params.LeaseID); err != nil {
		return WorktreeLease{}, err
	}

	return store.GetWorktreeLease(ctx, params.LeaseID)
}

func (store *Store) GetWorktreeLease(ctx context.Context, leaseID int64) (WorktreeLease, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT
			id,
			project_id,
			task_id,
			run_id,
			mode,
			branch_name,
			worktree_path,
			repo_root,
			state,
			heartbeat_at,
			released_at,
			cleaned_up_at,
			created_at,
			updated_at
		FROM worktree_leases
		WHERE id = ?
	`, leaseID)
	return scanWorktreeLease(row)
}

func (store *Store) GetActiveWorktreeLeaseByTaskRun(ctx context.Context, taskID int64, runID int64) (WorktreeLease, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT
			id,
			project_id,
			task_id,
			run_id,
			mode,
			branch_name,
			worktree_path,
			repo_root,
			state,
			heartbeat_at,
			released_at,
			cleaned_up_at,
			created_at,
			updated_at
		FROM worktree_leases
		WHERE task_id = ?
		  AND run_id = ?
		  AND state = 'active'
		ORDER BY id DESC
		LIMIT 1
	`, taskID, runID)
	return scanWorktreeLease(row)
}

func (store *Store) ListWorktreeLeases(ctx context.Context) ([]WorktreeLease, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT
			id,
			project_id,
			task_id,
			run_id,
			mode,
			branch_name,
			worktree_path,
			repo_root,
			state,
			heartbeat_at,
			released_at,
			cleaned_up_at,
			created_at,
			updated_at
		FROM worktree_leases
		ORDER BY id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var leases []WorktreeLease
	for rows.Next() {
		lease, err := scanWorktreeLease(rows)
		if err != nil {
			return nil, err
		}
		leases = append(leases, lease)
	}

	return leases, rows.Err()
}

func (store *Store) ListActiveWorktreeLeases(ctx context.Context) ([]WorktreeLease, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT
			id,
			project_id,
			task_id,
			run_id,
			mode,
			branch_name,
			worktree_path,
			repo_root,
			state,
			heartbeat_at,
			released_at,
			cleaned_up_at,
			created_at,
			updated_at
		FROM worktree_leases
		WHERE state = 'active'
		ORDER BY id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var leases []WorktreeLease
	for rows.Next() {
		lease, err := scanWorktreeLease(rows)
		if err != nil {
			return nil, err
		}
		leases = append(leases, lease)
	}

	return leases, rows.Err()
}

func (store *Store) ListHeartbeatEligibleWorktreeLeases(ctx context.Context) ([]WorktreeLease, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT
			wl.id,
			wl.project_id,
			wl.task_id,
			wl.run_id,
			wl.mode,
			wl.branch_name,
			wl.worktree_path,
			wl.repo_root,
			wl.state,
			wl.heartbeat_at,
			wl.released_at,
			wl.cleaned_up_at,
			wl.created_at,
			wl.updated_at
		FROM worktree_leases wl
		JOIN tasks t ON t.id = wl.task_id
		JOIN runs r ON r.id = wl.run_id
		WHERE wl.state = 'active'
		  AND wl.cleaned_up_at IS NULL
		  AND t.current_run_id = wl.run_id
		  AND t.status IN ('preparing', 'running')
		  AND r.status IN ('preparing', 'running')
		ORDER BY wl.id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var leases []WorktreeLease
	for rows.Next() {
		lease, err := scanWorktreeLease(rows)
		if err != nil {
			return nil, err
		}
		leases = append(leases, lease)
	}

	return leases, rows.Err()
}

func (store *Store) ListCleanupEligibleWorktreeLeases(ctx context.Context, staleBefore time.Time) ([]WorktreeLease, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT
			id,
			project_id,
			task_id,
			run_id,
			mode,
			branch_name,
			worktree_path,
			repo_root,
			state,
			heartbeat_at,
			released_at,
			cleaned_up_at,
			created_at,
			updated_at
		FROM worktree_leases
		WHERE cleaned_up_at IS NULL
		  AND (
			state = 'released'
			OR (
				state = 'active'
				AND heartbeat_at < ?
				AND NOT EXISTS (
					SELECT 1
					FROM tasks t
					JOIN runs r ON r.id = worktree_leases.run_id
					WHERE t.id = worktree_leases.task_id
					  AND t.current_run_id = worktree_leases.run_id
					  AND t.status IN ('preparing', 'running')
					  AND r.status IN ('preparing', 'running')
				)
			)
		  )
		ORDER BY id ASC
	`, formatTime(staleBefore))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var leases []WorktreeLease
	for rows.Next() {
		lease, err := scanWorktreeLease(rows)
		if err != nil {
			return nil, err
		}
		leases = append(leases, lease)
	}

	return leases, rows.Err()
}

func (store *Store) MarkWorktreeLeaseCleanedUp(ctx context.Context, leaseID int64) (WorktreeLease, error) {
	now := store.now()
	if _, err := store.db.ExecContext(ctx, `
		UPDATE worktree_leases
		SET state = 'cleaned', cleaned_up_at = ?, updated_at = ?
		WHERE id = ?
	`, formatTime(now), formatTime(now), leaseID); err != nil {
		return WorktreeLease{}, err
	}

	return store.GetWorktreeLease(ctx, leaseID)
}

func (store *Store) RecordProjectionFreshness(ctx context.Context, params RecordProjectionFreshnessParams) (ProjectionFreshness, error) {
	now := store.now()
	if _, err := store.db.ExecContext(ctx, `
		INSERT INTO projection_freshness (surface, status, refreshed_at, details_json, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(surface) DO UPDATE SET
			status = excluded.status,
			refreshed_at = excluded.refreshed_at,
			details_json = excluded.details_json,
			updated_at = excluded.updated_at
	`, params.Surface, params.Status, formatTime(now), params.DetailsJSON, formatTime(now)); err != nil {
		return ProjectionFreshness{}, err
	}

	return store.GetProjectionFreshness(ctx, params.Surface)
}

func (store *Store) GetRuntimeState(ctx context.Context) (RuntimeState, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT
			singleton_key,
			boot_id,
			status,
			pid,
			started_at,
			ready_at,
			last_heartbeat_at,
			last_shutdown_reason,
			last_error,
			updated_at
		FROM runtime_state
		WHERE singleton_key = ?
	`, runtimeStateSingletonKey)
	return scanRuntimeState(row)
}

func (store *Store) UpsertRuntimeState(ctx context.Context, params UpsertRuntimeStateParams, options RuntimeStateWriteOptions) (RuntimeState, error) {
	updatedAt := params.UpdatedAt.UTC()
	if updatedAt.IsZero() {
		updatedAt = store.now()
	}

	startedAt := params.StartedAt.UTC()
	if startedAt.IsZero() {
		startedAt = updatedAt
	}

	lastHeartbeatAt := params.LastHeartbeatAt.UTC()
	if lastHeartbeatAt.IsZero() {
		lastHeartbeatAt = updatedAt
	}

	var readyAtValue any
	if params.ReadyAt != nil {
		readyAtUTC := params.ReadyAt.UTC()
		params.ReadyAt = &readyAtUTC
		readyAtValue = formatTime(readyAtUTC)
	}

	state := RuntimeState{
		SingletonKey:       runtimeStateSingletonKey,
		BootID:             params.BootID,
		Status:             params.Status,
		PID:                params.PID,
		StartedAt:          startedAt,
		ReadyAt:            params.ReadyAt,
		LastHeartbeatAt:    lastHeartbeatAt,
		LastShutdownReason: params.LastShutdownReason,
		LastError:          params.LastError,
		UpdatedAt:          updatedAt,
	}

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		if options.ExpectedBootID != "" || !options.ExpectedUpdatedAt.IsZero() {
			current, err := getRuntimeStateForBootTx(ctx, tx, options.ExpectedBootID)
			if err != nil {
				return err
			}
			if params.BootID != "" && options.ExpectedBootID != "" && params.BootID != options.ExpectedBootID {
				return ErrRuntimeStateBootMismatch
			}
			if !options.ExpectedUpdatedAt.IsZero() && !current.UpdatedAt.Equal(options.ExpectedUpdatedAt.UTC()) {
				return ErrRuntimeStateConcurrentUpdate
			}
		}

		if _, err := tx.ExecContext(ctx, `
			INSERT INTO runtime_state (
				singleton_key,
				boot_id,
				status,
				pid,
				started_at,
				ready_at,
				last_heartbeat_at,
				last_shutdown_reason,
				last_error,
				updated_at
			)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(singleton_key) DO UPDATE SET
				boot_id = excluded.boot_id,
				status = excluded.status,
				pid = excluded.pid,
				started_at = excluded.started_at,
				ready_at = excluded.ready_at,
				last_heartbeat_at = excluded.last_heartbeat_at,
				last_shutdown_reason = excluded.last_shutdown_reason,
				last_error = excluded.last_error,
				updated_at = excluded.updated_at
		`,
			state.SingletonKey,
			state.BootID,
			state.Status,
			state.PID,
			formatTime(state.StartedAt),
			readyAtValue,
			formatTime(state.LastHeartbeatAt),
			state.LastShutdownReason,
			state.LastError,
			formatTime(state.UpdatedAt),
		); err != nil {
			return err
		}

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamService,
			StreamID:   runtimeStateStreamID,
			EventType:  runtimeevents.EventServiceLifecycleChanged,
			Scope:      runtimeStateScope,
			Payload: runtimeevents.ServiceLifecyclePayload{
				BootID: state.BootID,
				Status: state.Status,
				Reason: options.EventReason,
				PID:    state.PID,
			},
			OccurredAt: state.UpdatedAt,
		})
	})

	return state, err
}

func (store *Store) UpdateRuntimeHeartbeat(ctx context.Context, expectedBootID string) (RuntimeState, error) {
	now := store.now()
	var state RuntimeState

	err := store.withTx(ctx, func(tx *sql.Tx) error {
		current, err := getRuntimeStateForBootTx(ctx, tx, expectedBootID)
		if err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE runtime_state
			SET last_heartbeat_at = ?, updated_at = ?
			WHERE singleton_key = ?
		`, formatTime(now), formatTime(now), runtimeStateSingletonKey); err != nil {
			return err
		}

		current.LastHeartbeatAt = now
		current.UpdatedAt = now
		state = current

		return appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamService,
			StreamID:   runtimeStateStreamID,
			EventType:  runtimeevents.EventServiceHeartbeatRecorded,
			Scope:      runtimeStateScope,
			Payload: runtimeevents.ServiceHeartbeatPayload{
				BootID: state.BootID,
				Status: state.Status,
				PID:    state.PID,
			},
			OccurredAt: now,
		})
	})

	return state, err
}

func (store *Store) GetProjectionFreshness(ctx context.Context, surface string) (ProjectionFreshness, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT surface, status, refreshed_at, details_json, updated_at
		FROM projection_freshness
		WHERE surface = ?
	`, surface)
	return scanProjectionFreshness(row)
}

func (store *Store) ListProjectionFreshness(ctx context.Context) ([]ProjectionFreshness, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT surface, status, refreshed_at, details_json, updated_at
		FROM projection_freshness
		ORDER BY surface ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var records []ProjectionFreshness
	for rows.Next() {
		record, err := scanProjectionFreshness(rows)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}

	return records, rows.Err()
}

func (store *Store) ListStaleProjectionFreshness(ctx context.Context, staleBefore time.Time) ([]ProjectionFreshness, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT surface, status, refreshed_at, details_json, updated_at
		FROM projection_freshness
		WHERE refreshed_at < ?
		ORDER BY refreshed_at ASC, surface ASC
	`, formatTime(staleBefore))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var records []ProjectionFreshness
	for rows.Next() {
		record, err := scanProjectionFreshness(rows)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}

	return records, rows.Err()
}

func (store *Store) ListEvents(ctx context.Context, params ListEventsParams) ([]runtimeevents.Record, error) {
	query := `
		SELECT id, stream_type, stream_id, event_type, event_version, scope, project_id, task_id, run_id, payload_json, occurred_at
		FROM events
		WHERE 1 = 1
	`
	var args []any
	if params.ProjectID != nil {
		query += ` AND project_id = ?`
		args = append(args, *params.ProjectID)
	}
	if params.TaskID != nil {
		query += ` AND task_id = ?`
		args = append(args, *params.TaskID)
	}
	if params.RunID != nil {
		query += ` AND run_id = ?`
		args = append(args, *params.RunID)
	}
	query += ` ORDER BY id ASC`

	rows, err := store.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var records []runtimeevents.Record
	for rows.Next() {
		record, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}

	return records, rows.Err()
}

type sqlQueryRow interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (store *Store) getTaskTx(ctx context.Context, tx *sql.Tx, taskID int64) (Task, error) {
	return store.getTaskQuery(ctx, tx, taskID)
}

func (store *Store) getWorkspaceTx(ctx context.Context, tx *sql.Tx, workspaceID int64) (Workspace, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT
			w.id,
			w.key,
			w.name,
			w.owner_ref,
			w.default_companion_key,
			w.status,
			COALESCE(NULLIF(p.policy_json, ''), '{}') AS policy_json,
			w.created_at,
			w.updated_at
		FROM workspaces w
		LEFT JOIN workspace_policies p ON p.workspace_id = w.id
		WHERE w.id = ?
	`, workspaceID)
	return scanWorkspace(row)
}

func (store *Store) getWorkspaceByKeyTx(ctx context.Context, tx *sql.Tx, key string) (Workspace, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT
			w.id,
			w.key,
			w.name,
			w.owner_ref,
			w.default_companion_key,
			w.status,
			COALESCE(NULLIF(p.policy_json, ''), '{}') AS policy_json,
			w.created_at,
			w.updated_at
		FROM workspaces w
		LEFT JOIN workspace_policies p ON p.workspace_id = w.id
		WHERE w.key = ?
	`, key)
	return scanWorkspace(row)
}

func (store *Store) getTaskQuery(ctx context.Context, queryer sqlQueryRow, taskID int64) (Task, error) {
	row := queryer.QueryRowContext(ctx, `
		SELECT id, project_id, key, title, acceptance_criteria_json, action_key, status, scope, requested_by, workspace_id, initiative_id, companion_id, follow_up_obligation_id, follow_up_occurrence_key, work_kind, execution_intent, execution_intent_source, summary, terminal_reason, artifacts_json, current_run_id, next_eligible_at, priority, last_error, retry_count, max_attempts, blocked_reason, created_at, updated_at
		FROM tasks
		WHERE id = ?
	`, taskID)
	return scanTask(row)
}

func (store *Store) getFollowUpObligationTx(ctx context.Context, tx *sql.Tx, obligationID int64) (FollowUpObligation, error) {
	return store.getFollowUpObligationQuery(ctx, tx, obligationID)
}

func (store *Store) getFollowUpObligationQuery(ctx context.Context, queryer sqlQueryRow, obligationID int64) (FollowUpObligation, error) {
	row := queryer.QueryRowContext(ctx, `
		SELECT
			id,
			workspace_id,
			initiative_id,
			companion_id,
			target_project_id,
			title,
			status,
			cadence_json,
			next_due_at,
			last_materialized_at,
			last_completed_at,
			policy_json,
			created_at,
			updated_at
		FROM follow_up_obligations
		WHERE id = ?
	`, obligationID)
	return scanFollowUpObligation(row)
}

func (store *Store) getProjectTx(ctx context.Context, tx *sql.Tx, projectID int64) (Project, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT id, key, name, scope, git_root, default_branch, github_repo, manifest_path, created_at, updated_at
		FROM projects
		WHERE id = ?
	`, projectID)
	return scanProject(row)
}

func projectIDForIntakeScopeTx(ctx context.Context, tx *sql.Tx, scopeValue string, scopeKey string) (*int64, error) {
	scopeValue = strings.TrimSpace(scopeValue)
	scopeKey = strings.TrimSpace(scopeKey)
	if scopeKey == "" || (scopeValue != "project" && scopeValue != "odin-core") {
		return nil, nil
	}

	var projectID int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM projects WHERE key = ?`, scopeKey).Scan(&projectID)
	switch {
	case err == nil:
		return &projectID, nil
	case errors.Is(err, sql.ErrNoRows):
		return nil, nil
	default:
		return nil, err
	}
}

func (store *Store) upsertProjectTx(ctx context.Context, tx *sql.Tx, params UpsertProjectParams, now time.Time) (Project, error) {
	result, err := tx.ExecContext(ctx, `
		INSERT INTO projects (key, name, scope, git_root, default_branch, github_repo, manifest_path, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(key) DO NOTHING
	`,
		params.Key,
		params.Name,
		params.Scope,
		params.GitRoot,
		params.DefaultBranch,
		nullIfEmpty(params.GitHubRepo),
		params.ManifestPath,
		formatTime(now),
		formatTime(now),
	)
	if err != nil {
		return Project{}, err
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return Project{}, err
	}

	if rowsAffected == 0 {
		if _, err := tx.ExecContext(ctx, `
			UPDATE projects
			SET name = ?, scope = ?, git_root = ?, default_branch = ?, github_repo = ?, manifest_path = ?, updated_at = ?
			WHERE key = ?
		`,
			params.Name,
			params.Scope,
			params.GitRoot,
			params.DefaultBranch,
			nullIfEmpty(params.GitHubRepo),
			params.ManifestPath,
			formatTime(now),
			params.Key,
		); err != nil {
			return Project{}, err
		}
	}

	record, err := scanProject(tx.QueryRowContext(ctx, `
		SELECT id, key, name, scope, git_root, default_branch, github_repo, manifest_path, created_at, updated_at
		FROM projects
		WHERE key = ?
	`, params.Key))
	if err != nil {
		return Project{}, err
	}

	if rowsAffected > 0 {
		if err := appendEventTx(ctx, tx, eventInsert{
			StreamType: runtimeevents.StreamProject,
			StreamID:   record.ID,
			EventType:  runtimeevents.EventProjectCreated,
			Scope:      record.Scope,
			ProjectID:  &record.ID,
			Payload: runtimeevents.ProjectCreatedPayload{
				Key:           record.Key,
				Name:          record.Name,
				Scope:         record.Scope,
				GitRoot:       record.GitRoot,
				DefaultBranch: record.DefaultBranch,
				GitHubRepo:    record.GitHubRepo,
				ManifestPath:  record.ManifestPath,
			},
			OccurredAt: now,
		}); err != nil {
			return Project{}, err
		}
	}

	return record, nil
}

func (store *Store) upsertInitiativeTx(ctx context.Context, tx *sql.Tx, params UpsertInitiativeParams, now time.Time) (Initiative, error) {
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO initiatives (
			workspace_id,
			key,
			title,
			kind,
			status,
			summary,
			owner_companion_id,
			linked_project_id,
			created_at,
			updated_at
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(workspace_id, key) DO UPDATE SET
			title = excluded.title,
			kind = excluded.kind,
			status = excluded.status,
			summary = excluded.summary,
			owner_companion_id = excluded.owner_companion_id,
			linked_project_id = excluded.linked_project_id,
			updated_at = excluded.updated_at
	`,
		params.WorkspaceID,
		params.Key,
		params.Title,
		params.Kind,
		params.Status,
		params.Summary,
		nullInt64(params.OwnerCompanionID),
		nullInt64(params.LinkedProjectID),
		formatTime(now),
		formatTime(now),
	); err != nil {
		return Initiative{}, err
	}

	record, err := store.getInitiativeTx(ctx, tx, params.WorkspaceID, params.Key)
	if err != nil {
		return Initiative{}, err
	}

	return record, nil
}

func (store *Store) upsertCompanionTx(ctx context.Context, tx *sql.Tx, params UpsertCompanionParams, now time.Time) (Companion, error) {
	normalized, err := normalizeCompanionUpsertParams(params)
	if err != nil {
		return Companion{}, err
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO companions (
			workspace_id,
			key,
			title,
			kind,
			charter,
			status,
			initiative_scope_json,
			tool_policy_json,
			memory_policy_json,
			planning_policy_json,
			created_at,
			updated_at
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(workspace_id, key) DO UPDATE SET
			title = excluded.title,
			kind = excluded.kind,
			charter = excluded.charter,
			status = excluded.status,
			initiative_scope_json = excluded.initiative_scope_json,
			tool_policy_json = excluded.tool_policy_json,
			memory_policy_json = excluded.memory_policy_json,
			planning_policy_json = excluded.planning_policy_json,
			updated_at = excluded.updated_at
	`,
		normalized.WorkspaceID,
		normalized.Key,
		normalized.Title,
		normalized.Kind,
		normalized.Charter,
		normalized.Status,
		normalized.InitiativeScopeJSON,
		normalized.ToolPolicyJSON,
		normalized.MemoryPolicyJSON,
		normalized.PlanningPolicyJSON,
		formatTime(now),
		formatTime(now),
	); err != nil {
		return Companion{}, err
	}

	record, err := store.getCompanionTx(ctx, tx, normalized.WorkspaceID, normalized.Key)
	if err != nil {
		return Companion{}, err
	}

	return record, nil
}

func normalizeCompanionUpsertParams(params UpsertCompanionParams) (UpsertCompanionParams, error) {
	if !isCanonicalCompanionKind(params.Kind) {
		return UpsertCompanionParams{}, fmt.Errorf("invalid companion kind %q", params.Kind)
	}

	normalized := params

	var err error
	if normalized.InitiativeScopeJSON, err = normalizeCompanionJSON(normalized.InitiativeScopeJSON); err != nil {
		return UpsertCompanionParams{}, fmt.Errorf("invalid companion initiative scope JSON: %w", err)
	}
	if normalized.ToolPolicyJSON, err = normalizeCompanionJSON(normalized.ToolPolicyJSON); err != nil {
		return UpsertCompanionParams{}, fmt.Errorf("invalid companion tool policy JSON: %w", err)
	}
	if normalized.MemoryPolicyJSON, err = normalizeCompanionJSON(normalized.MemoryPolicyJSON); err != nil {
		return UpsertCompanionParams{}, fmt.Errorf("invalid companion memory policy JSON: %w", err)
	}
	if normalized.PlanningPolicyJSON, err = normalizeCompanionJSON(normalized.PlanningPolicyJSON); err != nil {
		return UpsertCompanionParams{}, fmt.Errorf("invalid companion planning policy JSON: %w", err)
	}

	return normalized, nil
}

func normalizeCompanionJSON(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return `{}`, nil
	}
	if !json.Valid([]byte(trimmed)) {
		return "", fmt.Errorf("value must be valid JSON")
	}
	return trimmed, nil
}

func normalizeDelegationJSON(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return `{}`, nil
	}
	if !json.Valid([]byte(trimmed)) {
		return "", fmt.Errorf("value must be valid JSON")
	}
	return trimmed, nil
}

func isCanonicalCompanionKind(kind string) bool {
	switch kind {
	case companionKindAssistant, companionKindAdvisor, companionKindOperator, companionKindSpecialist:
		return true
	default:
		return false
	}
}

func defaultCompanionParams(workspaceID int64, key string) UpsertCompanionParams {
	title := defaultCompanionTitleDefault
	if key == "primary" {
		title = defaultCompanionTitlePrimary
	}

	return UpsertCompanionParams{
		WorkspaceID:         workspaceID,
		Key:                 key,
		Title:               title,
		Kind:                companionKindAssistant,
		Charter:             defaultCompanionCharter,
		Status:              defaultCompanionStatus,
		InitiativeScopeJSON: `{}`,
		ToolPolicyJSON:      `{}`,
		MemoryPolicyJSON:    `{}`,
		PlanningPolicyJSON:  `{}`,
	}
}

func (store *Store) ensureDefaultCompanionTx(ctx context.Context, tx *sql.Tx, workspaceID int64, key string, now time.Time) error {
	params := defaultCompanionParams(workspaceID, key)
	_, err := tx.ExecContext(ctx, `
		INSERT INTO companions (
			workspace_id,
			key,
			title,
			kind,
			charter,
			status,
			initiative_scope_json,
			tool_policy_json,
			memory_policy_json,
			planning_policy_json,
			created_at,
			updated_at
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(workspace_id, key) DO NOTHING
	`,
		params.WorkspaceID,
		params.Key,
		params.Title,
		params.Kind,
		params.Charter,
		params.Status,
		params.InitiativeScopeJSON,
		params.ToolPolicyJSON,
		params.MemoryPolicyJSON,
		params.PlanningPolicyJSON,
		formatTime(now),
		formatTime(now),
	)
	return err
}

func (store *Store) HasTable(ctx context.Context, tableName string) (bool, error) {
	var exists int
	if err := store.db.QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1
			FROM sqlite_master
			WHERE type = 'table' AND name = ?
		)
	`, tableName).Scan(&exists); err != nil {
		return false, err
	}
	return exists == 1, nil
}

func (store *Store) tableExistsTx(ctx context.Context, tx *sql.Tx, tableName string) (bool, error) {
	var exists int
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1
			FROM sqlite_master
			WHERE type = 'table' AND name = ?
		)
	`, tableName).Scan(&exists); err != nil {
		return false, err
	}
	return exists == 1, nil
}

func (store *Store) ensureWorkspaceTx(ctx context.Context, tx *sql.Tx, params CreateWorkspaceParams, now time.Time) (Workspace, error) {
	policyJSON := params.PolicyJSON
	if policyJSON == "" {
		policyJSON = `{}`
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO workspaces (key, name, owner_ref, default_companion_key, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(key) DO NOTHING
	`,
		params.Key,
		params.Name,
		params.OwnerRef,
		params.DefaultCompanionKey,
		params.Status,
		formatTime(now),
		formatTime(now),
	); err != nil {
		return Workspace{}, err
	}

	workspace, err := store.getWorkspaceByKeyTx(ctx, tx, params.Key)
	if err != nil {
		return Workspace{}, err
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO workspace_policies (workspace_id, policy_json, created_at, updated_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(workspace_id) DO NOTHING
	`, workspace.ID, policyJSON, formatTime(now), formatTime(now)); err != nil {
		return Workspace{}, err
	}

	hasCompanionsTable, err := store.tableExistsTx(ctx, tx, "companions")
	if err != nil {
		return Workspace{}, err
	}
	if hasCompanionsTable {
		if err := store.ensureDefaultCompanionTx(ctx, tx, workspace.ID, workspace.DefaultCompanionKey, now); err != nil {
			return Workspace{}, err
		}
	}

	return store.getWorkspaceByKeyTx(ctx, tx, params.Key)
}

func (store *Store) getRunTx(ctx context.Context, tx *sql.Tx, runID int64) (Run, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT id, task_id, executor, status, attempt, started_at, finished_at, summary, terminal_reason, artifacts_json
		FROM runs
		WHERE id = ?
	`, runID)
	return scanRun(row)
}

func (store *Store) getConversationTranscriptTx(ctx context.Context, tx *sql.Tx, transcriptID int64) (ConversationTranscript, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT
			id,
			project_id,
			task_id,
			run_id,
			scope,
			scope_key,
			mode,
			prompt,
			response,
			tool_summary,
			executor,
			created_at
		FROM conversation_transcripts
		WHERE id = ?
	`, transcriptID)
	return scanConversationTranscript(row)
}

func (store *Store) getMemorySummaryTx(ctx context.Context, tx *sql.Tx, memoryID int64) (MemorySummary, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT
			id,
			project_id,
			source_transcript_id,
			task_id,
			run_id,
			scope,
			scope_key,
			memory_type,
			summary,
			details_json,
			created_at,
			updated_at
		FROM memory_summaries
		WHERE id = ?
	`, memoryID)
	return scanMemorySummary(row)
}

func (store *Store) validateProjectTaskRunLineageTx(ctx context.Context, tx *sql.Tx, projectID *int64, taskID *int64, runID *int64, scope string, scopeKey string, recordLabel string) (Project, Task, Run, error) {
	var (
		project Project
		task    Task
		run     Run
		err     error
	)

	if projectID != nil {
		project, err = store.getProjectTx(ctx, tx, *projectID)
		if err != nil {
			return Project{}, Task{}, Run{}, err
		}
		if scope != "global" && strings.TrimSpace(scopeKey) != "" && project.Key != scopeKey {
			return Project{}, Task{}, Run{}, fmt.Errorf("%s scope key %q does not match project %q", recordLabel, scopeKey, project.Key)
		}
	}

	if taskID != nil {
		task, err = store.getTaskTx(ctx, tx, *taskID)
		if err != nil {
			return Project{}, Task{}, Run{}, err
		}
		if projectID != nil && task.ProjectID != *projectID {
			return Project{}, Task{}, Run{}, fmt.Errorf("%s task %d does not belong to project %d", recordLabel, task.ID, *projectID)
		}
		if strings.TrimSpace(scope) != "" && task.Scope != scope {
			return Project{}, Task{}, Run{}, fmt.Errorf("%s task %d has scope %q, want %q", recordLabel, task.ID, task.Scope, scope)
		}
	}

	if runID != nil {
		if taskID == nil {
			return Project{}, Task{}, Run{}, fmt.Errorf("%s run lineage requires task identity", recordLabel)
		}
		run, err = store.getRunTx(ctx, tx, *runID)
		if err != nil {
			return Project{}, Task{}, Run{}, err
		}
		if run.TaskID != *taskID {
			return Project{}, Task{}, Run{}, fmt.Errorf("%s run %d does not belong to task %d", recordLabel, run.ID, *taskID)
		}
	}

	return project, task, run, nil
}

func (store *Store) getLearningProposalTx(ctx context.Context, tx *sql.Tx, proposalID int64) (LearningProposal, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT id, project_id, proposal_type, scope, target_key, summary, hypothesis, change_payload_json, status, created_by, created_at, updated_at
		FROM learning_proposals
		WHERE id = ?
	`, proposalID)
	return scanLearningProposal(row)
}

func (store *Store) getCompanionTx(ctx context.Context, tx *sql.Tx, workspaceID int64, key string) (Companion, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT
			id,
			workspace_id,
			key,
			title,
			kind,
			charter,
			status,
			initiative_scope_json,
			tool_policy_json,
			memory_policy_json,
			planning_policy_json,
			display_name,
			icon,
			color,
			created_at,
			updated_at
		FROM companions
		WHERE workspace_id = ? AND key = ?
	`, workspaceID, key)
	return scanCompanion(row)
}

func (store *Store) getLearningPromotionTx(ctx context.Context, tx *sql.Tx, promotionID int64) (LearningPromotion, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT id, proposal_id, proposal_type, scope, target_key, status, supersedes_promotion_id, promoted_by, promoted_at, rolled_back_by, rolled_back_at, rollback_reason
		FROM learning_promotions
		WHERE id = ?
	`, promotionID)
	return scanLearningPromotion(row)
}

func (store *Store) getActiveLearningPromotionForTargetTx(ctx context.Context, tx *sql.Tx, proposalType string, scope string, targetKey string) (LearningPromotion, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT id, proposal_id, proposal_type, scope, target_key, status, supersedes_promotion_id, promoted_by, promoted_at, rolled_back_by, rolled_back_at, rollback_reason
		FROM learning_promotions
		WHERE proposal_type = ? AND scope = ? AND target_key = ? AND status = 'active'
	`, proposalType, scope, targetKey)
	return scanLearningPromotion(row)
}

func (store *Store) getRunWithTaskTx(ctx context.Context, tx *sql.Tx, runID int64) (Run, Task, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT
			r.id, r.task_id, r.executor, r.status, r.attempt, r.started_at, r.finished_at, r.summary, r.terminal_reason, r.artifacts_json,
			t.id, t.project_id, t.key, t.title, t.acceptance_criteria_json, t.action_key, t.status, t.scope, t.requested_by, t.workspace_id, t.initiative_id, t.companion_id, t.follow_up_obligation_id, t.follow_up_occurrence_key, t.work_kind, t.execution_intent, t.execution_intent_source, t.summary, t.terminal_reason, t.artifacts_json, t.current_run_id, t.next_eligible_at, t.priority, t.last_error, t.retry_count, t.max_attempts, t.blocked_reason, t.created_at, t.updated_at
		FROM runs r
		JOIN tasks t ON t.id = r.task_id
		WHERE r.id = ?
	`, runID)

	var run Run
	var task Task
	var finishedAt sql.NullString
	var summary sql.NullString
	var terminalReason sql.NullString
	var artifactsJSON sql.NullString
	var taskAcceptanceCriteriaJSON sql.NullString
	var taskSummary sql.NullString
	var taskTerminalReason sql.NullString
	var taskArtifactsJSON sql.NullString
	var currentRunID sql.NullInt64
	var workspaceID sql.NullInt64
	var initiativeID sql.NullInt64
	var companionID sql.NullInt64
	var followUpObligationID sql.NullInt64
	var followUpOccurrenceKey sql.NullString
	var workKind sql.NullString
	var executionIntent sql.NullString
	var executionIntentSource sql.NullString
	var nextEligibleAt string
	var priority int
	var lastError string
	var retryCount int
	var maxAttempts int
	var blockedReason string
	var startedAt string
	var taskCreatedAt string
	var taskUpdatedAt string

	if err := row.Scan(
		&run.ID,
		&run.TaskID,
		&run.Executor,
		&run.Status,
		&run.Attempt,
		&startedAt,
		&finishedAt,
		&summary,
		&terminalReason,
		&artifactsJSON,
		&task.ID,
		&task.ProjectID,
		&task.Key,
		&task.Title,
		&taskAcceptanceCriteriaJSON,
		&task.ActionKey,
		&task.Status,
		&task.Scope,
		&task.RequestedBy,
		&workspaceID,
		&initiativeID,
		&companionID,
		&followUpObligationID,
		&followUpOccurrenceKey,
		&workKind,
		&executionIntent,
		&executionIntentSource,
		&taskSummary,
		&taskTerminalReason,
		&taskArtifactsJSON,
		&currentRunID,
		&nextEligibleAt,
		&priority,
		&lastError,
		&retryCount,
		&maxAttempts,
		&blockedReason,
		&taskCreatedAt,
		&taskUpdatedAt,
	); err != nil {
		return Run{}, Task{}, err
	}

	var err error
	run.StartedAt, err = parseTime(startedAt)
	if err != nil {
		return Run{}, Task{}, err
	}
	run.FinishedAt, err = parseNullableTime(finishedAt)
	if err != nil {
		return Run{}, Task{}, err
	}
	run.Summary = summary.String
	run.TerminalReason = terminalReason.String
	run.ArtifactsJSON = normalizeArtifactsJSON(artifactsJSON.String)

	task.AcceptanceCriteria = DecodeAcceptanceCriteriaJSON(taskAcceptanceCriteriaJSON.String)
	task.WorkspaceID = nullableInt64Ptr(workspaceID)
	task.InitiativeID = nullableInt64Ptr(initiativeID)
	task.CompanionID = nullableInt64Ptr(companionID)
	task.FollowUpObligationID = nullableInt64Ptr(followUpObligationID)
	task.FollowUpOccurrenceKey = stringOrDefault(followUpOccurrenceKey, "")
	task.WorkKind = stringOrDefault(workKind, "")
	task.ExecutionIntent = stringOrDefault(executionIntent, "")
	task.ExecutionIntentSource = stringOrDefault(executionIntentSource, "")
	task.Summary = taskSummary.String
	task.TerminalReason = taskTerminalReason.String
	task.ArtifactsJSON = normalizeArtifactsJSON(taskArtifactsJSON.String)
	task.CurrentRunID = nullableInt64Ptr(currentRunID)
	task.NextEligibleAt, err = parseTime(nextEligibleAt)
	if err != nil {
		return Run{}, Task{}, err
	}
	task.Priority = priority
	task.LastError = lastError
	task.RetryCount = retryCount
	task.MaxAttempts = maxAttempts
	task.BlockedReason = blockedReason
	task.CreatedAt, err = parseTime(taskCreatedAt)
	if err != nil {
		return Run{}, Task{}, err
	}
	task.UpdatedAt, err = parseTime(taskUpdatedAt)
	if err != nil {
		return Run{}, Task{}, err
	}

	return run, task, nil
}

func (store *Store) getApprovalWithTaskTx(ctx context.Context, tx *sql.Tx, approvalID int64) (Approval, Task, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT
			a.id, a.task_id, a.run_id, a.status, a.requested_at, a.resolved_at, a.decision_by, a.reason, a.policy_snapshot_hash, a.runtime_snapshot_hash,
			t.id, t.project_id, t.key, t.title, t.acceptance_criteria_json, t.action_key, t.status, t.scope, t.requested_by, t.workspace_id, t.initiative_id, t.companion_id, t.follow_up_obligation_id, t.follow_up_occurrence_key, t.work_kind, t.execution_intent, t.execution_intent_source, t.summary, t.terminal_reason, t.artifacts_json, t.current_run_id, t.next_eligible_at, t.priority, t.last_error, t.retry_count, t.max_attempts, t.blocked_reason, t.created_at, t.updated_at
		FROM approvals a
		JOIN tasks t ON t.id = a.task_id
		WHERE a.id = ?
	`, approvalID)

	var approval Approval
	var task Task
	var runID sql.NullInt64
	var resolvedAt sql.NullString
	var decisionBy sql.NullString
	var reason sql.NullString
	var requestedAt string
	var policySnapshotHash string
	var runtimeSnapshotHash string
	var taskAcceptanceCriteriaJSON sql.NullString
	var taskSummary sql.NullString
	var taskTerminalReason sql.NullString
	var taskArtifactsJSON sql.NullString
	var currentRunID sql.NullInt64
	var workspaceID sql.NullInt64
	var initiativeID sql.NullInt64
	var companionID sql.NullInt64
	var followUpObligationID sql.NullInt64
	var followUpOccurrenceKey sql.NullString
	var workKind sql.NullString
	var executionIntent sql.NullString
	var executionIntentSource sql.NullString
	var nextEligibleAt string
	var priority int
	var lastError string
	var retryCount int
	var maxAttempts int
	var blockedReason string
	var taskCreatedAt string
	var taskUpdatedAt string

	if err := row.Scan(
		&approval.ID,
		&approval.TaskID,
		&runID,
		&approval.Status,
		&requestedAt,
		&resolvedAt,
		&decisionBy,
		&reason,
		&policySnapshotHash,
		&runtimeSnapshotHash,
		&task.ID,
		&task.ProjectID,
		&task.Key,
		&task.Title,
		&taskAcceptanceCriteriaJSON,
		&task.ActionKey,
		&task.Status,
		&task.Scope,
		&task.RequestedBy,
		&workspaceID,
		&initiativeID,
		&companionID,
		&followUpObligationID,
		&followUpOccurrenceKey,
		&workKind,
		&executionIntent,
		&executionIntentSource,
		&taskSummary,
		&taskTerminalReason,
		&taskArtifactsJSON,
		&currentRunID,
		&nextEligibleAt,
		&priority,
		&lastError,
		&retryCount,
		&maxAttempts,
		&blockedReason,
		&taskCreatedAt,
		&taskUpdatedAt,
	); err != nil {
		return Approval{}, Task{}, err
	}

	var err error
	approval.RunID = nullableInt64Ptr(runID)
	approval.RequestedAt, err = parseTime(requestedAt)
	if err != nil {
		return Approval{}, Task{}, err
	}
	approval.ResolvedAt, err = parseNullableTime(resolvedAt)
	if err != nil {
		return Approval{}, Task{}, err
	}
	approval.DecisionBy = decisionBy.String
	approval.Reason = reason.String
	approval.PolicySnapshotHash = policySnapshotHash
	approval.RuntimeSnapshotHash = runtimeSnapshotHash

	task.AcceptanceCriteria = DecodeAcceptanceCriteriaJSON(taskAcceptanceCriteriaJSON.String)
	task.WorkspaceID = nullableInt64Ptr(workspaceID)
	task.InitiativeID = nullableInt64Ptr(initiativeID)
	task.CompanionID = nullableInt64Ptr(companionID)
	task.FollowUpObligationID = nullableInt64Ptr(followUpObligationID)
	task.FollowUpOccurrenceKey = stringOrDefault(followUpOccurrenceKey, "")
	task.WorkKind = stringOrDefault(workKind, "")
	task.ExecutionIntent = stringOrDefault(executionIntent, "")
	task.ExecutionIntentSource = stringOrDefault(executionIntentSource, "")
	task.Summary = taskSummary.String
	task.TerminalReason = taskTerminalReason.String
	task.ArtifactsJSON = normalizeArtifactsJSON(taskArtifactsJSON.String)
	task.CurrentRunID = nullableInt64Ptr(currentRunID)
	task.NextEligibleAt, err = parseTime(nextEligibleAt)
	if err != nil {
		return Approval{}, Task{}, err
	}
	task.Priority = priority
	task.LastError = lastError
	task.RetryCount = retryCount
	task.MaxAttempts = maxAttempts
	task.BlockedReason = blockedReason
	task.CreatedAt, err = parseTime(taskCreatedAt)
	if err != nil {
		return Approval{}, Task{}, err
	}
	task.UpdatedAt, err = parseTime(taskUpdatedAt)
	if err != nil {
		return Approval{}, Task{}, err
	}

	return approval, task, nil
}

func (store *Store) getIncidentTx(ctx context.Context, tx *sql.Tx, incidentID int64) (Incident, contextualIDs, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT
			i.id, i.run_id, i.severity, i.status, i.summary, i.details_json, i.opened_at, i.updated_at,
			t.project_id, t.id, t.scope
		FROM incidents i
		LEFT JOIN runs r ON r.id = i.run_id
		LEFT JOIN tasks t ON t.id = r.task_id
		WHERE i.id = ?
	`, incidentID)

	var incident Incident
	var runID sql.NullInt64
	var openedAt string
	var updatedAt string
	var projectID sql.NullInt64
	var taskID sql.NullInt64
	var scope sql.NullString
	if err := row.Scan(
		&incident.ID,
		&runID,
		&incident.Severity,
		&incident.Status,
		&incident.Summary,
		&incident.DetailsJSON,
		&openedAt,
		&updatedAt,
		&projectID,
		&taskID,
		&scope,
	); err != nil {
		return Incident{}, contextualIDs{}, err
	}

	var err error
	incident.RunID = nullableInt64Ptr(runID)
	incident.OpenedAt, err = parseTime(openedAt)
	if err != nil {
		return Incident{}, contextualIDs{}, err
	}
	incident.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return Incident{}, contextualIDs{}, err
	}

	return incident, contextualIDs{
		ProjectID: nullableInt64Ptr(projectID),
		TaskID:    nullableInt64Ptr(taskID),
		Scope:     stringOrDefault(scope, "global"),
	}, nil
}

type contextualIDs struct {
	ProjectID *int64
	TaskID    *int64
	Scope     string
}

func (store *Store) runContextTx(ctx context.Context, tx *sql.Tx, runID *int64) (contextualIDs, error) {
	if runID == nil {
		return contextualIDs{Scope: "global"}, nil
	}

	row := tx.QueryRowContext(ctx, `
		SELECT t.project_id, t.id, t.scope
		FROM runs r
		JOIN tasks t ON t.id = r.task_id
		WHERE r.id = ?
	`, *runID)

	var projectID int64
	var taskID int64
	var scope string
	if err := row.Scan(&projectID, &taskID, &scope); err != nil {
		return contextualIDs{}, err
	}

	return contextualIDs{
		ProjectID: &projectID,
		TaskID:    &taskID,
		Scope:     scope,
	}, nil
}

func (store *Store) recoveryContextTx(ctx context.Context, tx *sql.Tx, incidentID *int64, runID *int64) (contextualIDs, error) {
	if runID != nil {
		return store.runContextTx(ctx, tx, runID)
	}
	if incidentID == nil {
		return contextualIDs{Scope: "global"}, nil
	}

	row := tx.QueryRowContext(ctx, `
		SELECT t.project_id, t.id, t.scope
		FROM incidents i
		LEFT JOIN runs r ON r.id = i.run_id
		LEFT JOIN tasks t ON t.id = r.task_id
		WHERE i.id = ?
	`, *incidentID)

	var projectID sql.NullInt64
	var taskID sql.NullInt64
	var scope sql.NullString
	if err := row.Scan(&projectID, &taskID, &scope); err != nil {
		return contextualIDs{}, err
	}

	return contextualIDs{
		ProjectID: nullableInt64Ptr(projectID),
		TaskID:    nullableInt64Ptr(taskID),
		Scope:     stringOrDefault(scope, "global"),
	}, nil
}

func (store *Store) contextPacketContextTx(ctx context.Context, tx *sql.Tx, taskID *int64, runID *int64) (contextualIDs, error) {
	if taskID != nil {
		row := tx.QueryRowContext(ctx, `SELECT project_id, scope FROM tasks WHERE id = ?`, *taskID)
		var projectID int64
		var scope string
		if err := row.Scan(&projectID, &scope); err != nil {
			return contextualIDs{}, err
		}
		return contextualIDs{ProjectID: &projectID, TaskID: taskID, Scope: scope}, nil
	}

	return store.runContextTx(ctx, tx, runID)
}

func (store *Store) getRecoveryTx(ctx context.Context, tx *sql.Tx, recoveryID int64) (Recovery, contextualIDs, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT
			rec.id, rec.incident_id, rec.run_id, rec.status, rec.strategy, rec.details_json, rec.started_at, rec.finished_at, rec.updated_at,
			t.project_id, t.id, t.scope
		FROM recoveries rec
		LEFT JOIN runs r ON r.id = rec.run_id
		LEFT JOIN tasks t ON t.id = r.task_id
		WHERE rec.id = ?
	`, recoveryID)

	var recovery Recovery
	var incidentID sql.NullInt64
	var runID sql.NullInt64
	var finishedAt sql.NullString
	var startedAt string
	var updatedAt string
	var projectID sql.NullInt64
	var taskID sql.NullInt64
	var scope sql.NullString

	if err := row.Scan(
		&recovery.ID,
		&incidentID,
		&runID,
		&recovery.Status,
		&recovery.Strategy,
		&recovery.DetailsJSON,
		&startedAt,
		&finishedAt,
		&updatedAt,
		&projectID,
		&taskID,
		&scope,
	); err != nil {
		return Recovery{}, contextualIDs{}, err
	}

	var err error
	recovery.IncidentID = nullableInt64Ptr(incidentID)
	recovery.RunID = nullableInt64Ptr(runID)
	recovery.StartedAt, err = parseTime(startedAt)
	if err != nil {
		return Recovery{}, contextualIDs{}, err
	}
	recovery.FinishedAt, err = parseNullableTime(finishedAt)
	if err != nil {
		return Recovery{}, contextualIDs{}, err
	}
	recovery.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return Recovery{}, contextualIDs{}, err
	}

	return recovery, contextualIDs{
		ProjectID: nullableInt64Ptr(projectID),
		TaskID:    nullableInt64Ptr(taskID),
		Scope:     stringOrDefault(scope, "global"),
	}, nil
}

func (store *Store) withTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollbackOnError(tx)

	if err := fn(tx); err != nil {
		return err
	}

	return tx.Commit()
}

func (store *Store) withImmediateTx(ctx context.Context, fn func(migrationExecutor) error) error {
	conn, err := store.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	committed := false
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return err
	}
	defer rollbackImmediate(ctx, conn, &committed)

	if err := fn(conn); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return err
	}
	committed = true
	return nil
}

func (store *Store) getInitiativeTx(ctx context.Context, tx *sql.Tx, workspaceID int64, key string) (Initiative, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT id, workspace_id, key, title, kind, status, summary, owner_companion_id, linked_project_id, created_at, updated_at
		FROM initiatives
		WHERE workspace_id = ? AND key = ?
	`, workspaceID, key)
	return scanInitiative(row)
}

func (store *Store) getIntakeItemTx(ctx context.Context, tx *sql.Tx, id int64) (IntakeItem, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT id, workspace_id, source_family, external_object_id, event_kind, subject, dedupe_key,
			dedupe_recipe_version, source_facts_json, status, scope, scope_key, summary,
			conversation_transcript_id, canonical_intake_item_id, goal_id, suppression_reason, routing_notes,
			received_at, created_at, updated_at
		FROM intake_items
		WHERE id = ?
	`, id)
	return scanIntakeItem(row)
}

type eventInsert struct {
	StreamType runtimeevents.StreamType
	StreamID   int64
	EventType  runtimeevents.Type
	Scope      string
	ProjectID  *int64
	TaskID     *int64
	RunID      *int64
	Payload    any
	OccurredAt time.Time
	Version    int
}

func appendEventTx(ctx context.Context, tx migrationExecutor, params eventInsert) error {
	payload, err := runtimeevents.EncodePayload(params.Payload)
	if err != nil {
		return err
	}

	version := params.Version
	if version == 0 {
		version = 1
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO events (stream_type, stream_id, event_type, event_version, scope, project_id, task_id, run_id, payload_json, occurred_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		string(params.StreamType),
		params.StreamID,
		string(params.EventType),
		version,
		params.Scope,
		nullInt64(params.ProjectID),
		nullInt64(params.TaskID),
		nullInt64(params.RunID),
		string(payload),
		formatTime(params.OccurredAt),
	)
	return err
}

func appendDelegationEventTx(ctx context.Context, tx migrationExecutor, delegation Delegation, eventType runtimeevents.Type, payload any, occurredAt time.Time) error {
	return appendEventTx(ctx, tx, eventInsert{
		StreamType: runtimeevents.StreamDelegation,
		StreamID:   delegation.ID,
		EventType:  eventType,
		Scope:      delegation.Scope,
		ProjectID:  &delegation.ProjectID,
		TaskID:     &delegation.ParentTaskID,
		RunID:      delegation.ParentRunID,
		Payload:    payload,
		OccurredAt: occurredAt,
	})
}

func normalizeCreateContextPacketParams(params CreateContextPacketParams) CreateContextPacketParams {
	if params.PacketScope == "" {
		switch params.PacketKind {
		case "project":
			params.PacketScope = "project_context"
		case "run":
			params.PacketScope = "run_context"
		default:
			params.PacketScope = "task_wake_packet"
		}
	}
	if params.Trigger == "" {
		params.Trigger = "handoff"
	}
	if params.Status == "" {
		params.Status = "active"
	}
	return params
}

func normalizeCreateSkillArtifactParams(params CreateSkillArtifactParams) CreateSkillArtifactParams {
	params.SkillKey = strings.TrimSpace(params.SkillKey)
	params.Scope = strings.TrimSpace(params.Scope)
	if params.Scope == "" {
		params.Scope = "repo"
	}
	params.Status = strings.TrimSpace(params.Status)
	if params.Status == "" {
		params.Status = "review_required"
	}
	params.ArtifactType = strings.TrimSpace(params.ArtifactType)
	if params.ArtifactType == "" {
		params.ArtifactType = "skill_output"
	}
	params.OutputJSON = strings.TrimSpace(params.OutputJSON)
	if params.OutputJSON == "" {
		params.OutputJSON = "{}"
	}
	params.PermissionsJSON = strings.TrimSpace(params.PermissionsJSON)
	if params.PermissionsJSON == "" {
		params.PermissionsJSON = "[]"
	}
	return params
}

func skillEventStreamID(skillKey string) int64 {
	if strings.TrimSpace(skillKey) == "" {
		return 0
	}
	hasher := fnv.New64a()
	_, _ = hasher.Write([]byte(skillKey))
	return int64(hasher.Sum64() & 0x7fffffffffffffff)
}

func normalizeAutomationTriggerParams(params UpsertAutomationTriggerParams) UpsertAutomationTriggerParams {
	params.WorkspaceID = defaultString(params.WorkspaceID, "default")
	params.Key = strings.TrimSpace(params.Key)
	params.InitiativeKey = strings.TrimSpace(params.InitiativeKey)
	params.Kind = strings.ToLower(defaultString(params.Kind, "schedule"))
	params.Status = strings.ToLower(defaultString(params.Status, "enabled"))
	params.RuleJSON = strings.TrimSpace(params.RuleJSON)
	if params.RuleJSON == "" {
		params.RuleJSON = "{}"
	}
	params.RuleSummary = strings.TrimSpace(params.RuleSummary)
	params.WorkItemTitle = strings.TrimSpace(params.WorkItemTitle)
	return params
}

func automationTriggerSelectSQL() string {
	return `
		SELECT at.id, at.workspace_id, at.key, at.project_id, at.initiative_key, at.kind, at.status,
			at.rule_json, at.rule_summary, at.work_item_title, at.next_eligible_at, at.last_evaluated_at,
			at.last_materialized_at, at.last_materialization_key, at.last_work_item_id, COALESCE(t.key, ''),
			at.created_at, at.updated_at
		FROM automation_triggers at
		LEFT JOIN tasks t ON t.id = at.last_work_item_id
	`
}

func automationTriggerExecutionIntent(trigger AutomationTrigger) (string, string) {
	var rule map[string]any
	if err := json.Unmarshal([]byte(trigger.RuleJSON), &rule); err != nil {
		return "", ""
	}
	intent, ok := rule["execution_intent"].(string)
	if !ok {
		intent, _ = rule["intent"].(string)
	}
	intent = strings.ToLower(strings.TrimSpace(intent))
	switch intent {
	case "read_only", "mutation", "governance", "destructive":
		return intent, "trigger"
	default:
		return "", ""
	}
}

func automationTriggerEnvelope(trigger AutomationTrigger, params FireAutomationTriggerParams, source string, materializationKey string, recoveryState string, now time.Time) *runtimeevents.AutomationTriggerEnvelope {
	if recoveryState == "" {
		recoveryState = "not_started"
	}
	source = defaultString(source, defaultString(params.Source, "manual"))
	envelope := &runtimeevents.AutomationTriggerEnvelope{
		Source:        source,
		TriggerType:   defaultString(trigger.Kind, "schedule"),
		DedupeKey:     materializationKey,
		OccurredAt:    now.UTC().Format(time.RFC3339),
		RecoveryState: recoveryState,
	}
	if params.DueAt != nil {
		envelope.DueAt = params.DueAt.UTC().Format(time.RFC3339)
	}
	if params.SourceOccurredAt != nil {
		envelope.SourceOccurredAt = params.SourceOccurredAt.UTC().Format(time.RFC3339)
	}
	metadata := automationTriggerRuleMetadata(trigger)
	if metadata.schedule != nil {
		envelope.Schedule = metadata.schedule
	}
	if metadata.executionIntent != "" {
		envelope.Risk = &runtimeevents.AutomationTriggerRiskEnvelope{
			ExecutionIntent:  metadata.executionIntent,
			ApprovalRequired: automationTriggerIntentNeedsApproval(metadata.executionIntent),
		}
	}
	return envelope
}

type automationTriggerRuleMetadataResult struct {
	schedule        *runtimeevents.AutomationTriggerScheduleEnvelope
	executionIntent string
}

func automationTriggerRuleMetadata(trigger AutomationTrigger) automationTriggerRuleMetadataResult {
	var rule struct {
		Summary         string `json:"summary"`
		Cadence         string `json:"cadence"`
		Cron            string `json:"cron"`
		QuietHours      string `json:"quiet_hours"`
		QuietTimezone   string `json:"quiet_timezone"`
		ExecutionIntent string `json:"execution_intent"`
		Intent          string `json:"intent"`
	}
	_ = json.Unmarshal([]byte(trigger.RuleJSON), &rule)
	schedule := runtimeevents.AutomationTriggerScheduleEnvelope{
		Summary:       defaultString(rule.Summary, trigger.RuleSummary),
		Cadence:       strings.TrimSpace(rule.Cadence),
		Cron:          strings.TrimSpace(rule.Cron),
		QuietHours:    strings.TrimSpace(rule.QuietHours),
		QuietTimezone: strings.TrimSpace(rule.QuietTimezone),
	}
	result := automationTriggerRuleMetadataResult{}
	if schedule.Summary != "" || schedule.Cadence != "" || schedule.Cron != "" || schedule.QuietHours != "" || schedule.QuietTimezone != "" {
		result.schedule = &schedule
	}
	intent := strings.ToLower(strings.TrimSpace(rule.ExecutionIntent))
	if intent == "" {
		intent = strings.ToLower(strings.TrimSpace(rule.Intent))
	}
	switch intent {
	case "read_only", "mutation", "governance", "destructive":
		result.executionIntent = intent
	}
	return result
}

func automationTriggerIntentNeedsApproval(intent string) bool {
	switch strings.ToLower(strings.TrimSpace(intent)) {
	case "governance", "destructive":
		return true
	default:
		return false
	}
}

func (store *Store) getAutomationTriggerByIDQuery(ctx context.Context, queryer sqlQueryRow, id int64) (AutomationTrigger, error) {
	row := queryer.QueryRowContext(ctx, automationTriggerSelectSQL()+` WHERE at.id = ?`, id)
	return scanAutomationTrigger(row)
}

func (store *Store) getAutomationTriggerByWorkspaceKeyQuery(ctx context.Context, queryer sqlQueryRow, workspaceID string, key string) (AutomationTrigger, error) {
	row := queryer.QueryRowContext(ctx, automationTriggerSelectSQL()+` WHERE at.workspace_id = ? AND at.key = ?`, workspaceID, key)
	return scanAutomationTrigger(row)
}

func (store *Store) listAutomationTriggersQuery(ctx context.Context, query string, args ...any) ([]AutomationTrigger, error) {
	rows, err := store.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	triggers := make([]AutomationTrigger, 0)
	for rows.Next() {
		trigger, err := scanAutomationTrigger(rows)
		if err != nil {
			return nil, err
		}
		triggers = append(triggers, trigger)
	}
	return triggers, rows.Err()
}

func (store *Store) getAutomationTriggerMaterializationTx(ctx context.Context, tx *sql.Tx, triggerID int64, materializationKey string) (AutomationTriggerMaterialization, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT id, trigger_id, materialization_key, task_id, reason, requested_by, created_at, updated_at
		FROM automation_trigger_materializations
		WHERE trigger_id = ? AND materialization_key = ?
	`, triggerID, materializationKey)
	return scanAutomationTriggerMaterialization(row)
}

func (store *Store) createAutomationTriggerTaskTx(ctx context.Context, tx *sql.Tx, trigger AutomationTrigger, project Project, materializationKey string, params FireAutomationTriggerParams, now time.Time) (Task, error) {
	taskKey := automationTriggerTaskKey(trigger.Key, materializationKey)
	title := trigger.WorkItemTitle
	if title == "" {
		title = "Automation trigger " + trigger.Key
	}
	requestedBy := "automation_trigger:" + trigger.Key
	executionIntent, executionIntentSource := automationTriggerExecutionIntent(trigger)
	if strings.TrimSpace(params.WorkKind) != "" && strings.TrimSpace(params.ArtifactsJSON) != "" {
		executionIntentSource = "skill_binding:trigger"
	}
	workKind := defaultString(strings.TrimSpace(params.WorkKind), "automation_trigger")
	artifactsJSON := normalizeArtifactsJSON(params.ArtifactsJSON)
	acceptanceCriteria := NormalizeAcceptanceCriteria(automationTriggerAcceptanceCriteria(trigger, params))
	acceptanceCriteriaJSON := EncodeAcceptanceCriteriaJSON(acceptanceCriteria)
	result, err := tx.ExecContext(ctx, `
		INSERT INTO tasks (
			project_id, key, title, acceptance_criteria_json, action_key, status, scope, requested_by, workspace_id, initiative_id,
			companion_id, follow_up_obligation_id, follow_up_occurrence_key, work_kind, execution_intent,
			execution_intent_source, current_run_id,
			summary, terminal_reason, artifacts_json, created_at, updated_at
		)
		VALUES (?, ?, ?, ?, '', 'queued', ?, ?, NULL, NULL, NULL, NULL, NULL, ?, ?, ?, NULL, '', '', ?, ?, ?)
	`,
		trigger.ProjectID,
		taskKey,
		title,
		acceptanceCriteriaJSON,
		project.Scope,
		requestedBy,
		workKind,
		executionIntent,
		executionIntentSource,
		artifactsJSON,
		formatTime(now),
		formatTime(now),
	)
	if err != nil {
		return Task{}, err
	}
	taskID, err := result.LastInsertId()
	if err != nil {
		return Task{}, err
	}
	task := Task{
		ID:                    taskID,
		ProjectID:             trigger.ProjectID,
		Key:                   taskKey,
		Title:                 title,
		AcceptanceCriteria:    acceptanceCriteria,
		Status:                "queued",
		Scope:                 project.Scope,
		RequestedBy:           requestedBy,
		WorkKind:              workKind,
		ExecutionIntent:       executionIntent,
		ExecutionIntentSource: executionIntentSource,
		ArtifactsJSON:         artifactsJSON,
		NextEligibleAt:        time.Time{},
		Priority:              100,
		MaxAttempts:           3,
		CreatedAt:             now,
		UpdatedAt:             now,
	}
	if err := appendEventTx(ctx, tx, eventInsert{
		StreamType: runtimeevents.StreamTask,
		StreamID:   task.ID,
		EventType:  runtimeevents.EventTaskCreated,
		Scope:      task.Scope,
		ProjectID:  &project.ID,
		TaskID:     &task.ID,
		Payload: runtimeevents.TaskCreatedPayload{
			Key:                   task.Key,
			Title:                 task.Title,
			Status:                task.Status,
			Scope:                 task.Scope,
			RequestedBy:           task.RequestedBy,
			NextEligibleAt:        formatTime(task.NextEligibleAt),
			Priority:              task.Priority,
			MaxAttempts:           task.MaxAttempts,
			ExecutionIntent:       task.ExecutionIntent,
			ExecutionIntentSource: task.ExecutionIntentSource,
		},
		OccurredAt: now,
	}); err != nil {
		return Task{}, err
	}
	return task, nil
}

func automationTriggerAcceptanceCriteria(trigger AutomationTrigger, params FireAutomationTriggerParams) []string {
	summary := strings.TrimSpace(trigger.RuleSummary)
	if summary == "" {
		summary = "automation trigger " + trigger.Key
	}
	return []string{
		fmt.Sprintf("Review the automation trigger materialization for %q and record the outcome.", summary),
		"Preserve read-only/operator-safe behavior and do not mutate external systems unless the trigger intent and approval policy explicitly allow it.",
	}
}

func (store *Store) createAutomationTriggerMaterializationTx(ctx context.Context, tx *sql.Tx, triggerID int64, materializationKey string, taskID int64, reason string, requestedBy string, now time.Time) (AutomationTriggerMaterialization, error) {
	result, err := tx.ExecContext(ctx, `
		INSERT INTO automation_trigger_materializations (
			trigger_id, materialization_key, task_id, reason, requested_by, created_at, updated_at
		)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, triggerID, materializationKey, taskID, reason, requestedBy, formatTime(now), formatTime(now))
	if err != nil {
		return AutomationTriggerMaterialization{}, err
	}
	materializationID, err := result.LastInsertId()
	if err != nil {
		return AutomationTriggerMaterialization{}, err
	}
	return AutomationTriggerMaterialization{
		ID:                 materializationID,
		TriggerID:          triggerID,
		MaterializationKey: materializationKey,
		TaskID:             taskID,
		Reason:             reason,
		RequestedBy:        requestedBy,
		CreatedAt:          now,
		UpdatedAt:          now,
	}, nil
}

func (store *Store) updateAutomationTriggerEvaluationTx(ctx context.Context, tx *sql.Tx, triggerID int64, now time.Time, setNext bool, next *time.Time) error {
	if setNext {
		_, err := tx.ExecContext(ctx, `
			UPDATE automation_triggers
			SET last_evaluated_at = ?, next_eligible_at = ?, updated_at = ?
			WHERE id = ?
		`, formatTime(now), nullTime(next), formatTime(now), triggerID)
		return err
	}
	_, err := tx.ExecContext(ctx, `
		UPDATE automation_triggers
		SET last_evaluated_at = ?, updated_at = ?
		WHERE id = ?
	`, formatTime(now), formatTime(now), triggerID)
	return err
}

func (store *Store) updateAutomationTriggerMaterializedTx(ctx context.Context, tx *sql.Tx, triggerID int64, materializationKey string, taskID int64, now time.Time, setNext bool, next *time.Time) error {
	if setNext {
		_, err := tx.ExecContext(ctx, `
			UPDATE automation_triggers
			SET last_evaluated_at = ?, last_materialized_at = ?, last_materialization_key = ?,
				last_work_item_id = ?, next_eligible_at = ?, updated_at = ?
			WHERE id = ?
		`, formatTime(now), formatTime(now), materializationKey, taskID, nullTime(next), formatTime(now), triggerID)
		return err
	}
	_, err := tx.ExecContext(ctx, `
		UPDATE automation_triggers
		SET last_evaluated_at = ?, last_materialized_at = ?, last_materialization_key = ?,
			last_work_item_id = ?, updated_at = ?
		WHERE id = ?
	`, formatTime(now), formatTime(now), materializationKey, taskID, formatTime(now), triggerID)
	return err
}

func (store *Store) automationTriggerEventScopeTx(ctx context.Context, tx *sql.Tx, trigger AutomationTrigger) string {
	project, err := store.getProjectTx(ctx, tx, trigger.ProjectID)
	if err == nil && strings.TrimSpace(project.Scope) != "" {
		return project.Scope
	}
	if strings.TrimSpace(trigger.Kind) != "" {
		return trigger.Kind
	}
	return "automation_trigger"
}

func appendAutomationTriggerEvaluatedEvent(ctx context.Context, tx *sql.Tx, trigger AutomationTrigger, scope string, source string, materializationKey string, createdWorkItem bool, params FireAutomationTriggerParams, now time.Time) error {
	return appendEventTx(ctx, tx, eventInsert{
		StreamType: runtimeevents.StreamAutomationTrigger,
		StreamID:   trigger.ID,
		EventType:  runtimeevents.EventAutomationTriggerEvaluated,
		Scope:      scope,
		ProjectID:  &trigger.ProjectID,
		Payload: runtimeevents.AutomationTriggerEvaluatedPayload{
			WorkspaceID:        trigger.WorkspaceID,
			Key:                trigger.Key,
			Source:             source,
			MaterializationKey: materializationKey,
			Status:             trigger.Status,
			CreatedWorkItem:    createdWorkItem,
			SourceEventID:      params.SourceEventID,
			SourceEventType:    params.SourceEventType,
			Envelope:           automationTriggerEnvelope(trigger, params, source, materializationKey, "not_started", now),
		},
		OccurredAt: now,
	})
}

func automationTriggerTaskKey(triggerKey string, materializationKey string) string {
	base := strings.ToLower(strings.TrimSpace(triggerKey))
	base = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			return r
		}
		return '-'
	}, base)
	base = strings.Trim(base, "-")
	if base == "" {
		base = "trigger"
	}
	hasher := fnv.New64a()
	_, _ = hasher.Write([]byte(materializationKey))
	return fmt.Sprintf("automation-%s-%x", base, hasher.Sum64())
}

func scanProject(row interface{ Scan(...any) error }) (Project, error) {
	var project Project
	var githubRepo sql.NullString
	var createdAt string
	var updatedAt string
	if err := row.Scan(
		&project.ID,
		&project.Key,
		&project.Name,
		&project.Scope,
		&project.GitRoot,
		&project.DefaultBranch,
		&githubRepo,
		&project.ManifestPath,
		&createdAt,
		&updatedAt,
	); err != nil {
		return Project{}, err
	}

	var err error
	project.GitHubRepo = githubRepo.String
	project.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return Project{}, err
	}
	project.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return Project{}, err
	}
	return project, nil
}

func scanExternalIssue(row interface{ Scan(...any) error }) (ExternalIssue, error) {
	var issue ExternalIssue
	var acceptanceCriteriaJSON sql.NullString
	var lastSyncedAt string
	var createdAt string
	var updatedAt string
	if err := row.Scan(
		&issue.ID,
		&issue.ProjectID,
		&issue.Provider,
		&issue.Repo,
		&issue.Number,
		&issue.Title,
		&issue.BodyHash,
		&issue.URL,
		&issue.State,
		&issue.LabelsJSON,
		&issue.SyncStatus,
		&issue.SyncCursor,
		&acceptanceCriteriaJSON,
		&lastSyncedAt,
		&createdAt,
		&updatedAt,
	); err != nil {
		return ExternalIssue{}, err
	}

	var err error
	issue.AcceptanceCriteria = DecodeAcceptanceCriteriaJSON(acceptanceCriteriaJSON.String)
	issue.LastSyncedAt, err = parseTime(lastSyncedAt)
	if err != nil {
		return ExternalIssue{}, err
	}
	issue.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return ExternalIssue{}, err
	}
	issue.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return ExternalIssue{}, err
	}
	return issue, nil
}

func scanPullRequestHandoff(row interface{ Scan(...any) error }) (PullRequestHandoff, error) {
	var handoff PullRequestHandoff
	var testsJSON sql.NullString
	var risksJSON sql.NullString
	var blockersJSON sql.NullString
	var selectedRolesJSON sql.NullString
	var createdAt string
	var updatedAt string
	if err := row.Scan(
		&handoff.ID,
		&handoff.ProjectID,
		&handoff.Provider,
		&handoff.Repo,
		&handoff.Number,
		&handoff.URL,
		&handoff.State,
		&handoff.IssueURL,
		&handoff.Branch,
		&handoff.Title,
		&handoff.Summary,
		&testsJSON,
		&risksJSON,
		&blockersJSON,
		&selectedRolesJSON,
		&handoff.ReviewState,
		&createdAt,
		&updatedAt,
	); err != nil {
		return PullRequestHandoff{}, err
	}

	var err error
	handoff.Tests = DecodeStringListJSON(testsJSON.String)
	handoff.Risks = DecodeStringListJSON(risksJSON.String)
	handoff.Blockers = DecodeStringListJSON(blockersJSON.String)
	handoff.SelectedRoles = DecodeStringListJSON(selectedRolesJSON.String)
	handoff.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return PullRequestHandoff{}, err
	}
	handoff.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return PullRequestHandoff{}, err
	}
	return handoff, nil
}

func scanPullRequestReviewResult(row interface{ Scan(...any) error }) (PullRequestReviewResult, error) {
	var result PullRequestReviewResult
	var commentsJSON sql.NullString
	var blockersJSON sql.NullString
	var createdAt string
	var updatedAt string
	if err := row.Scan(
		&result.ID,
		&result.HandoffID,
		&result.Role,
		&result.State,
		&result.Summary,
		&commentsJSON,
		&blockersJSON,
		&result.Outcome,
		&createdAt,
		&updatedAt,
	); err != nil {
		return PullRequestReviewResult{}, err
	}

	var err error
	result.Comments = DecodeStringListJSON(commentsJSON.String)
	result.Blockers = DecodeStringListJSON(blockersJSON.String)
	result.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return PullRequestReviewResult{}, err
	}
	result.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return PullRequestReviewResult{}, err
	}
	return result, nil
}

func scanInitiative(row interface{ Scan(...any) error }) (Initiative, error) {
	var initiative Initiative
	var ownerCompanionID sql.NullInt64
	var linkedProjectID sql.NullInt64
	var createdAt string
	var updatedAt string
	if err := row.Scan(
		&initiative.ID,
		&initiative.WorkspaceID,
		&initiative.Key,
		&initiative.Title,
		&initiative.Kind,
		&initiative.Status,
		&initiative.Summary,
		&ownerCompanionID,
		&linkedProjectID,
		&createdAt,
		&updatedAt,
	); err != nil {
		return Initiative{}, err
	}

	var err error
	initiative.OwnerCompanionID = nullableInt64Ptr(ownerCompanionID)
	initiative.LinkedProjectID = nullableInt64Ptr(linkedProjectID)
	initiative.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return Initiative{}, err
	}
	initiative.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return Initiative{}, err
	}
	return initiative, nil
}

func scanCompanion(row interface{ Scan(...any) error }) (Companion, error) {
	var companion Companion
	var createdAt string
	var updatedAt string
	var displayName, icon, color sql.NullString
	if err := row.Scan(
		&companion.ID,
		&companion.WorkspaceID,
		&companion.Key,
		&companion.Title,
		&companion.Kind,
		&companion.Charter,
		&companion.Status,
		&companion.InitiativeScopeJSON,
		&companion.ToolPolicyJSON,
		&companion.MemoryPolicyJSON,
		&companion.PlanningPolicyJSON,
		&displayName,
		&icon,
		&color,
		&createdAt,
		&updatedAt,
	); err != nil {
		return Companion{}, err
	}
	companion.DisplayName = displayName.String
	companion.Icon = icon.String
	companion.Color = color.String

	var err error
	companion.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return Companion{}, err
	}
	companion.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return Companion{}, err
	}
	return companion, nil
}

func scanDelegation(row interface{ Scan(...any) error }) (Delegation, error) {
	var delegation Delegation
	var parentRunID sql.NullInt64
	var childTaskID sql.NullInt64
	var childRunID sql.NullInt64
	var worktreeLeaseID sql.NullInt64
	var createdAt string
	var updatedAt string
	if err := row.Scan(
		&delegation.ID,
		&delegation.ParentTaskID,
		&parentRunID,
		&delegation.ProjectID,
		&delegation.Scope,
		&delegation.DelegationKey,
		&delegation.Role,
		&delegation.ActionClass,
		&delegation.ActionKey,
		&delegation.MutationMode,
		&delegation.Status,
		&delegation.ConvergenceMode,
		&delegation.ArtifactTarget,
		&delegation.Executor,
		&childTaskID,
		&childRunID,
		&worktreeLeaseID,
		&delegation.BranchName,
		&delegation.DetailsJSON,
		&createdAt,
		&updatedAt,
	); err != nil {
		return Delegation{}, err
	}

	var err error
	delegation.ParentRunID = nullableInt64Ptr(parentRunID)
	delegation.ChildTaskID = nullableInt64Ptr(childTaskID)
	delegation.ChildRunID = nullableInt64Ptr(childRunID)
	delegation.WorktreeLeaseID = nullableInt64Ptr(worktreeLeaseID)
	delegation.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return Delegation{}, err
	}
	delegation.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return Delegation{}, err
	}
	return delegation, nil
}

func scanDelegationArtifact(row interface{ Scan(...any) error }) (DelegationArtifact, error) {
	var artifact DelegationArtifact
	var createdAt string
	if err := row.Scan(
		&artifact.ID,
		&artifact.DelegationID,
		&artifact.ArtifactType,
		&artifact.Summary,
		&artifact.DetailsJSON,
		&createdAt,
	); err != nil {
		return DelegationArtifact{}, err
	}

	var err error
	artifact.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return DelegationArtifact{}, err
	}
	return artifact, nil
}

func scanSkillArtifact(row interface{ Scan(...any) error }) (SkillArtifact, error) {
	var artifact SkillArtifact
	var projectID sql.NullInt64
	var reviewedAt sql.NullString
	var followOnTaskID sql.NullInt64
	var createdAt string
	var updatedAt string
	if err := row.Scan(
		&artifact.ID,
		&artifact.SkillKey,
		&artifact.Scope,
		&projectID,
		&artifact.Status,
		&artifact.ArtifactType,
		&artifact.Summary,
		&artifact.OutputJSON,
		&artifact.RawOutput,
		&artifact.HandlerRef,
		&artifact.ExecutionProfile,
		&artifact.PermissionsJSON,
		&artifact.ReviewDecision,
		&reviewedAt,
		&artifact.ReviewedBy,
		&artifact.ReviewReason,
		&followOnTaskID,
		&artifact.FollowOnTaskKey,
		&createdAt,
		&updatedAt,
	); err != nil {
		return SkillArtifact{}, err
	}

	artifact.ProjectID = nullableInt64Ptr(projectID)
	artifact.FollowOnTaskID = nullableInt64Ptr(followOnTaskID)
	var err error
	artifact.ReviewedAt, err = parseNullableTime(reviewedAt)
	if err != nil {
		return SkillArtifact{}, err
	}
	artifact.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return SkillArtifact{}, err
	}
	artifact.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return SkillArtifact{}, err
	}
	return artifact, nil
}

func scanWorkspace(row interface{ Scan(...any) error }) (Workspace, error) {
	var workspace Workspace
	var policyJSON sql.NullString
	var createdAt string
	var updatedAt string
	if err := row.Scan(
		&workspace.ID,
		&workspace.Key,
		&workspace.Name,
		&workspace.OwnerRef,
		&workspace.DefaultCompanionKey,
		&workspace.Status,
		&policyJSON,
		&createdAt,
		&updatedAt,
	); err != nil {
		return Workspace{}, err
	}

	var err error
	workspace.PolicyJSON = policyJSON.String
	if workspace.PolicyJSON == "" && !policyJSON.Valid {
		workspace.PolicyJSON = `{}`
	}
	workspace.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return Workspace{}, err
	}
	workspace.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return Workspace{}, err
	}
	return workspace, nil
}

func scanTask(row interface{ Scan(...any) error }) (Task, error) {
	var task Task
	var acceptanceCriteriaJSON sql.NullString
	var summary sql.NullString
	var terminalReason sql.NullString
	var artifactsJSON sql.NullString
	var currentRunID sql.NullInt64
	var workspaceID sql.NullInt64
	var initiativeID sql.NullInt64
	var companionID sql.NullInt64
	var followUpObligationID sql.NullInt64
	var followUpOccurrenceKey sql.NullString
	var workKind sql.NullString
	var executionIntent sql.NullString
	var executionIntentSource sql.NullString
	var nextEligibleAt string
	var createdAt string
	var updatedAt string
	if err := row.Scan(
		&task.ID,
		&task.ProjectID,
		&task.Key,
		&task.Title,
		&acceptanceCriteriaJSON,
		&task.ActionKey,
		&task.Status,
		&task.Scope,
		&task.RequestedBy,
		&workspaceID,
		&initiativeID,
		&companionID,
		&followUpObligationID,
		&followUpOccurrenceKey,
		&workKind,
		&executionIntent,
		&executionIntentSource,
		&summary,
		&terminalReason,
		&artifactsJSON,
		&currentRunID,
		&nextEligibleAt,
		&task.Priority,
		&task.LastError,
		&task.RetryCount,
		&task.MaxAttempts,
		&task.BlockedReason,
		&createdAt,
		&updatedAt,
	); err != nil {
		return Task{}, err
	}

	var err error
	task.AcceptanceCriteria = DecodeAcceptanceCriteriaJSON(acceptanceCriteriaJSON.String)
	task.WorkspaceID = nullableInt64Ptr(workspaceID)
	task.InitiativeID = nullableInt64Ptr(initiativeID)
	task.CompanionID = nullableInt64Ptr(companionID)
	task.FollowUpObligationID = nullableInt64Ptr(followUpObligationID)
	task.FollowUpOccurrenceKey = stringOrDefault(followUpOccurrenceKey, "")
	task.WorkKind = stringOrDefault(workKind, "")
	task.ExecutionIntent = stringOrDefault(executionIntent, "")
	task.ExecutionIntentSource = stringOrDefault(executionIntentSource, "")
	task.Summary = summary.String
	task.TerminalReason = terminalReason.String
	task.ArtifactsJSON = normalizeArtifactsJSON(artifactsJSON.String)
	task.CurrentRunID = nullableInt64Ptr(currentRunID)
	task.NextEligibleAt, err = parseTime(nextEligibleAt)
	if err != nil {
		return Task{}, err
	}
	task.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return Task{}, err
	}
	task.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return Task{}, err
	}
	return task, nil
}

func scanTaskIntake(row interface{ Scan(...any) error }) (TaskIntake, error) {
	var intake TaskIntake
	var createdAt string
	if err := row.Scan(
		&intake.ID,
		&intake.TaskID,
		&intake.Source,
		&intake.IntakeType,
		&intake.DedupKey,
		&intake.RequestedBy,
		&intake.PayloadJSON,
		&createdAt,
	); err != nil {
		return TaskIntake{}, err
	}

	var err error
	intake.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return TaskIntake{}, err
	}
	return intake, nil
}

func scanIntakeItem(row interface{ Scan(...any) error }) (IntakeItem, error) {
	var item IntakeItem
	var conversationTranscriptID sql.NullInt64
	var canonicalIntakeItemID sql.NullInt64
	var goalID sql.NullInt64
	var receivedAt string
	var createdAt string
	var updatedAt string
	if err := row.Scan(
		&item.ID,
		&item.WorkspaceID,
		&item.SourceFamily,
		&item.ExternalObjectID,
		&item.EventKind,
		&item.Subject,
		&item.DedupeKey,
		&item.DedupeRecipeVersion,
		&item.SourceFactsJSON,
		&item.Status,
		&item.Scope,
		&item.ScopeKey,
		&item.Summary,
		&conversationTranscriptID,
		&canonicalIntakeItemID,
		&goalID,
		&item.SuppressionReason,
		&item.RoutingNotes,
		&receivedAt,
		&createdAt,
		&updatedAt,
	); err != nil {
		return IntakeItem{}, err
	}

	item.ConversationTranscriptID = nullableInt64Ptr(conversationTranscriptID)
	item.CanonicalIntakeItemID = nullableInt64Ptr(canonicalIntakeItemID)
	item.GoalID = nullableInt64Ptr(goalID)
	var err error
	item.ReceivedAt, err = parseTime(receivedAt)
	if err != nil {
		return IntakeItem{}, err
	}
	item.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return IntakeItem{}, err
	}
	item.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return IntakeItem{}, err
	}
	return item, nil
}

func scanIntakeAttachment(row interface{ Scan(...any) error }) (IntakeAttachment, error) {
	var attachment IntakeAttachment
	var createdAt string
	var updatedAt string
	if err := row.Scan(
		&attachment.ID,
		&attachment.IntakeItemID,
		&attachment.Kind,
		&attachment.Filename,
		&attachment.ContentType,
		&attachment.SizeBytes,
		&attachment.SHA256,
		&attachment.Status,
		&attachment.Bytes,
		&createdAt,
		&updatedAt,
	); err != nil {
		return IntakeAttachment{}, err
	}
	var err error
	attachment.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return IntakeAttachment{}, err
	}
	attachment.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return IntakeAttachment{}, err
	}
	return attachment, nil
}

func scanAutomationTrigger(row interface{ Scan(...any) error }) (AutomationTrigger, error) {
	var trigger AutomationTrigger
	var projectID sql.NullInt64
	var nextEligibleAt sql.NullString
	var lastEvaluatedAt sql.NullString
	var lastMaterializedAt sql.NullString
	var lastWorkItemID sql.NullInt64
	var createdAt string
	var updatedAt string
	if err := row.Scan(
		&trigger.ID,
		&trigger.WorkspaceID,
		&trigger.Key,
		&projectID,
		&trigger.InitiativeKey,
		&trigger.Kind,
		&trigger.Status,
		&trigger.RuleJSON,
		&trigger.RuleSummary,
		&trigger.WorkItemTitle,
		&nextEligibleAt,
		&lastEvaluatedAt,
		&lastMaterializedAt,
		&trigger.LastMaterializationKey,
		&lastWorkItemID,
		&trigger.LastWorkItemKey,
		&createdAt,
		&updatedAt,
	); err != nil {
		return AutomationTrigger{}, err
	}
	if projectID.Valid {
		trigger.ProjectID = projectID.Int64
	}
	var err error
	trigger.NextEligibleAt, err = parseNullableTime(nextEligibleAt)
	if err != nil {
		return AutomationTrigger{}, err
	}
	trigger.LastEvaluatedAt, err = parseNullableTime(lastEvaluatedAt)
	if err != nil {
		return AutomationTrigger{}, err
	}
	trigger.LastMaterializedAt, err = parseNullableTime(lastMaterializedAt)
	if err != nil {
		return AutomationTrigger{}, err
	}
	trigger.LastWorkItemID = nullableInt64Ptr(lastWorkItemID)
	trigger.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return AutomationTrigger{}, err
	}
	trigger.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return AutomationTrigger{}, err
	}
	return trigger, nil
}

func scanAutomationTriggerMaterialization(row interface{ Scan(...any) error }) (AutomationTriggerMaterialization, error) {
	var materialization AutomationTriggerMaterialization
	var createdAt string
	var updatedAt string
	if err := row.Scan(
		&materialization.ID,
		&materialization.TriggerID,
		&materialization.MaterializationKey,
		&materialization.TaskID,
		&materialization.Reason,
		&materialization.RequestedBy,
		&createdAt,
		&updatedAt,
	); err != nil {
		return AutomationTriggerMaterialization{}, err
	}
	var err error
	materialization.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return AutomationTriggerMaterialization{}, err
	}
	materialization.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return AutomationTriggerMaterialization{}, err
	}
	return materialization, nil
}

func scanFollowUpObligation(row interface{ Scan(...any) error }) (FollowUpObligation, error) {
	var obligation FollowUpObligation
	var initiativeID sql.NullInt64
	var companionID sql.NullInt64
	var targetProjectID sql.NullInt64
	var lastMaterializedAt sql.NullString
	var lastCompletedAt sql.NullString
	var nextDueAt string
	var createdAt string
	var updatedAt string
	if err := row.Scan(
		&obligation.ID,
		&obligation.WorkspaceID,
		&initiativeID,
		&companionID,
		&targetProjectID,
		&obligation.Title,
		&obligation.Status,
		&obligation.CadenceJSON,
		&nextDueAt,
		&lastMaterializedAt,
		&lastCompletedAt,
		&obligation.PolicyJSON,
		&createdAt,
		&updatedAt,
	); err != nil {
		return FollowUpObligation{}, err
	}

	var err error
	obligation.InitiativeID = nullableInt64Ptr(initiativeID)
	obligation.CompanionID = nullableInt64Ptr(companionID)
	if !targetProjectID.Valid {
		return FollowUpObligation{}, fmt.Errorf("follow-up obligation missing target project")
	}
	obligation.TargetProjectID = targetProjectID.Int64
	obligation.NextDueAt, err = parseTime(nextDueAt)
	if err != nil {
		return FollowUpObligation{}, err
	}
	obligation.LastMaterializedAt, err = parseNullableTime(lastMaterializedAt)
	if err != nil {
		return FollowUpObligation{}, err
	}
	obligation.LastCompletedAt, err = parseNullableTime(lastCompletedAt)
	if err != nil {
		return FollowUpObligation{}, err
	}
	obligation.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return FollowUpObligation{}, err
	}
	obligation.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return FollowUpObligation{}, err
	}
	return obligation, nil
}

func scanRun(row interface{ Scan(...any) error }) (Run, error) {
	var run Run
	var finishedAt sql.NullString
	var summary sql.NullString
	var terminalReason sql.NullString
	var artifactsJSON sql.NullString
	var startedAt string
	if err := row.Scan(
		&run.ID,
		&run.TaskID,
		&run.Executor,
		&run.Status,
		&run.Attempt,
		&startedAt,
		&finishedAt,
		&summary,
		&terminalReason,
		&artifactsJSON,
	); err != nil {
		return Run{}, err
	}

	var err error
	run.StartedAt, err = parseTime(startedAt)
	if err != nil {
		return Run{}, err
	}
	run.FinishedAt, err = parseNullableTime(finishedAt)
	if err != nil {
		return Run{}, err
	}
	run.Summary = summary.String
	run.TerminalReason = terminalReason.String
	run.ArtifactsJSON = normalizeArtifactsJSON(artifactsJSON.String)
	return run, nil
}

func scanRunArtifact(row interface{ Scan(...any) error }) (RunArtifact, error) {
	var artifact RunArtifact
	var detailsJSON sql.NullString
	var createdAt string
	if err := row.Scan(
		&artifact.ID,
		&artifact.RunID,
		&artifact.ArtifactType,
		&artifact.Summary,
		&detailsJSON,
		&createdAt,
	); err != nil {
		return RunArtifact{}, err
	}

	var err error
	artifact.DetailsJSON = stringOrDefault(detailsJSON, "{}")
	artifact.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return RunArtifact{}, err
	}
	return artifact, nil
}

func scanMemoryEntry(row interface{ Scan(...any) error }) (MemoryEntry, error) {
	var entry MemoryEntry
	var initiativeID sql.NullInt64
	var companionID sql.NullInt64
	var taskID sql.NullInt64
	var runID sql.NullInt64
	var createdAt string
	var updatedAt string
	if err := row.Scan(
		&entry.ID,
		&entry.WorkspaceID,
		&initiativeID,
		&companionID,
		&taskID,
		&runID,
		&entry.EntryType,
		&entry.VisibilityScope,
		&entry.RetentionClass,
		&entry.Summary,
		&entry.Content,
		&entry.MetadataJSON,
		&createdAt,
		&updatedAt,
	); err != nil {
		return MemoryEntry{}, err
	}

	var err error
	entry.InitiativeID = nullableInt64Ptr(initiativeID)
	entry.CompanionID = nullableInt64Ptr(companionID)
	entry.TaskID = nullableInt64Ptr(taskID)
	entry.RunID = nullableInt64Ptr(runID)
	entry.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return MemoryEntry{}, err
	}
	entry.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return MemoryEntry{}, err
	}
	return entry, nil
}

func scanApproval(row interface{ Scan(...any) error }) (Approval, error) {
	var approval Approval
	var runID sql.NullInt64
	var resolvedAt sql.NullString
	var decisionBy sql.NullString
	var reason sql.NullString
	var requestedAt string
	var policySnapshotHash string
	var runtimeSnapshotHash string
	if err := row.Scan(
		&approval.ID,
		&approval.TaskID,
		&runID,
		&approval.Status,
		&requestedAt,
		&resolvedAt,
		&decisionBy,
		&reason,
		&policySnapshotHash,
		&runtimeSnapshotHash,
	); err != nil {
		return Approval{}, err
	}

	var err error
	approval.RunID = nullableInt64Ptr(runID)
	approval.RequestedAt, err = parseTime(requestedAt)
	if err != nil {
		return Approval{}, err
	}
	approval.ResolvedAt, err = parseNullableTime(resolvedAt)
	if err != nil {
		return Approval{}, err
	}
	approval.DecisionBy = decisionBy.String
	approval.Reason = reason.String
	approval.PolicySnapshotHash = policySnapshotHash
	approval.RuntimeSnapshotHash = runtimeSnapshotHash
	return approval, nil
}

func scanBrowserMutationRequest(row interface{ Scan(...any) error }) (BrowserMutationRequest, error) {
	var request BrowserMutationRequest
	var browserSessionID sql.NullInt64
	var createdAt string
	if err := row.Scan(
		&request.ID,
		&request.ApprovalID,
		&request.TaskID,
		&request.ActionKind,
		&request.AllowedDomains,
		&request.StartURL,
		&browserSessionID,
		&request.PayloadJSON,
		&request.PayloadHash,
		&createdAt,
	); err != nil {
		return BrowserMutationRequest{}, err
	}
	var err error
	request.BrowserSessionID = nullableInt64Ptr(browserSessionID)
	request.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return BrowserMutationRequest{}, err
	}
	return request, nil
}

func scanIncident(row interface{ Scan(...any) error }) (Incident, error) {
	var incident Incident
	var runID sql.NullInt64
	var openedAt string
	var updatedAt string
	if err := row.Scan(
		&incident.ID,
		&runID,
		&incident.Severity,
		&incident.Status,
		&incident.Summary,
		&incident.DetailsJSON,
		&openedAt,
		&updatedAt,
	); err != nil {
		return Incident{}, err
	}

	var err error
	incident.RunID = nullableInt64Ptr(runID)
	incident.OpenedAt, err = parseTime(openedAt)
	if err != nil {
		return Incident{}, err
	}
	incident.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return Incident{}, err
	}
	return incident, nil
}

func scanRecovery(row interface{ Scan(...any) error }) (Recovery, error) {
	var recovery Recovery
	var incidentID sql.NullInt64
	var runID sql.NullInt64
	var startedAt string
	var finishedAt sql.NullString
	var updatedAt string
	if err := row.Scan(
		&recovery.ID,
		&incidentID,
		&runID,
		&recovery.Status,
		&recovery.Strategy,
		&recovery.DetailsJSON,
		&startedAt,
		&finishedAt,
		&updatedAt,
	); err != nil {
		return Recovery{}, err
	}

	var err error
	recovery.IncidentID = nullableInt64Ptr(incidentID)
	recovery.RunID = nullableInt64Ptr(runID)
	recovery.StartedAt, err = parseTime(startedAt)
	if err != nil {
		return Recovery{}, err
	}
	recovery.FinishedAt, err = parseNullableTime(finishedAt)
	if err != nil {
		return Recovery{}, err
	}
	recovery.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return Recovery{}, err
	}
	return recovery, nil
}

func scanContextPacket(row interface{ Scan(...any) error }) (ContextPacket, error) {
	var packet ContextPacket
	var taskID sql.NullInt64
	var runID sql.NullInt64
	var supersedesPacketID sql.NullInt64
	var createdAt string
	if err := row.Scan(
		&packet.ID,
		&taskID,
		&runID,
		&packet.PacketKind,
		&packet.PacketScope,
		&packet.Trigger,
		&packet.CheckpointKey,
		&supersedesPacketID,
		&packet.Status,
		&packet.Summary,
		&packet.PayloadJSON,
		&createdAt,
	); err != nil {
		return ContextPacket{}, err
	}

	var err error
	packet.TaskID = nullableInt64Ptr(taskID)
	packet.RunID = nullableInt64Ptr(runID)
	packet.SupersedesPacketID = nullableInt64Ptr(supersedesPacketID)
	packet.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return ContextPacket{}, err
	}
	return packet, nil
}

func (store *Store) getContextPacketTx(ctx context.Context, tx *sql.Tx, packetID int64) (ContextPacket, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT
			id,
			task_id,
			run_id,
			packet_kind,
			packet_scope,
			trigger,
			checkpoint_key,
			supersedes_packet_id,
			status,
			summary,
			payload_json,
			created_at
		FROM context_packets
		WHERE id = ?
	`, packetID)
	return scanContextPacket(row)
}

func scanConversationTranscript(row interface{ Scan(...any) error }) (ConversationTranscript, error) {
	var transcript ConversationTranscript
	var projectID sql.NullInt64
	var taskID sql.NullInt64
	var runID sql.NullInt64
	var createdAt string
	if err := row.Scan(
		&transcript.ID,
		&projectID,
		&taskID,
		&runID,
		&transcript.Scope,
		&transcript.ScopeKey,
		&transcript.Mode,
		&transcript.Prompt,
		&transcript.Response,
		&transcript.ToolSummary,
		&transcript.Executor,
		&createdAt,
	); err != nil {
		return ConversationTranscript{}, err
	}

	var err error
	transcript.ProjectID = nullableInt64Ptr(projectID)
	transcript.TaskID = nullableInt64Ptr(taskID)
	transcript.RunID = nullableInt64Ptr(runID)
	transcript.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return ConversationTranscript{}, err
	}
	return transcript, nil
}

func scanMemorySummary(row interface{ Scan(...any) error }) (MemorySummary, error) {
	var summary MemorySummary
	var projectID sql.NullInt64
	var sourceTranscriptID sql.NullInt64
	var taskID sql.NullInt64
	var runID sql.NullInt64
	var createdAt string
	var updatedAt string
	if err := row.Scan(
		&summary.ID,
		&projectID,
		&sourceTranscriptID,
		&taskID,
		&runID,
		&summary.Scope,
		&summary.ScopeKey,
		&summary.MemoryType,
		&summary.Summary,
		&summary.DetailsJSON,
		&createdAt,
		&updatedAt,
	); err != nil {
		return MemorySummary{}, err
	}

	var err error
	summary.ProjectID = nullableInt64Ptr(projectID)
	summary.SourceTranscriptID = nullableInt64Ptr(sourceTranscriptID)
	summary.TaskID = nullableInt64Ptr(taskID)
	summary.RunID = nullableInt64Ptr(runID)
	summary.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return MemorySummary{}, err
	}
	summary.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return MemorySummary{}, err
	}
	return summary, nil
}

func scanWorkspaceProfile(row interface{ Scan(...any) error }) (WorkspaceProfile, error) {
	var profile WorkspaceProfile
	var createdAt string
	var updatedAt string
	if err := row.Scan(
		&profile.ID,
		&profile.WorkspaceID,
		&profile.PreferencesJSON,
		&profile.BoundariesJSON,
		&profile.CadenceDefaultsJSON,
		&createdAt,
		&updatedAt,
	); err != nil {
		return WorkspaceProfile{}, err
	}

	var err error
	profile.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return WorkspaceProfile{}, err
	}
	profile.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return WorkspaceProfile{}, err
	}
	return profile, nil
}
func scanProjectTransition(row interface{ Scan(...any) error }) (ProjectTransition, error) {
	var transition ProjectTransition
	var changedAt string
	if err := row.Scan(
		&transition.ProjectID,
		&transition.State,
		&transition.Controller,
		&transition.LimitedActionsJSON,
		&transition.Notes,
		&transition.ChangedBy,
		&changedAt,
	); err != nil {
		return ProjectTransition{}, err
	}

	var err error
	transition.ID = transition.ProjectID
	transition.ChangedAt, err = parseTime(changedAt)
	if err != nil {
		return ProjectTransition{}, err
	}
	return transition, nil
}

func scanProjectTransitionReport(row interface{ Scan(...any) error }) (ProjectTransitionReport, error) {
	var report ProjectTransitionReport
	var recordedAt string
	if err := row.Scan(
		&report.ID,
		&report.ProjectID,
		&report.ReportType,
		&report.Summary,
		&report.DetailsJSON,
		&recordedAt,
	); err != nil {
		return ProjectTransitionReport{}, err
	}

	var err error
	report.RecordedAt, err = parseTime(recordedAt)
	if err != nil {
		return ProjectTransitionReport{}, err
	}
	return report, nil
}

func scanLearningProposal(row interface{ Scan(...any) error }) (LearningProposal, error) {
	var proposal LearningProposal
	var projectID sql.NullInt64
	var createdAt string
	var updatedAt string
	if err := row.Scan(
		&proposal.ID,
		&projectID,
		&proposal.ProposalType,
		&proposal.Scope,
		&proposal.TargetKey,
		&proposal.Summary,
		&proposal.Hypothesis,
		&proposal.ChangePayloadJSON,
		&proposal.Status,
		&proposal.CreatedBy,
		&createdAt,
		&updatedAt,
	); err != nil {
		return LearningProposal{}, err
	}

	var err error
	proposal.ProjectID = nullableInt64Ptr(projectID)
	proposal.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return LearningProposal{}, err
	}
	proposal.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return LearningProposal{}, err
	}
	return proposal, nil
}

func scanLearningEvaluation(row interface{ Scan(...any) error }) (LearningEvaluation, error) {
	var evaluation LearningEvaluation
	var recordedAt string
	if err := row.Scan(
		&evaluation.ID,
		&evaluation.ProposalID,
		&evaluation.FixtureKey,
		&evaluation.Mode,
		&evaluation.Score,
		&evaluation.BaselineSummaryJSON,
		&evaluation.CandidateSummaryJSON,
		&evaluation.ResultSummary,
		&evaluation.Outcome,
		&recordedAt,
	); err != nil {
		return LearningEvaluation{}, err
	}

	var err error
	evaluation.RecordedAt, err = parseTime(recordedAt)
	if err != nil {
		return LearningEvaluation{}, err
	}
	return evaluation, nil
}

func scanLearningPromotion(row interface{ Scan(...any) error }) (LearningPromotion, error) {
	var promotion LearningPromotion
	var supersedesPromotionID sql.NullInt64
	var promotedAt string
	var rolledBackBy sql.NullString
	var rolledBackAt sql.NullString
	if err := row.Scan(
		&promotion.ID,
		&promotion.ProposalID,
		&promotion.ProposalType,
		&promotion.Scope,
		&promotion.TargetKey,
		&promotion.Status,
		&supersedesPromotionID,
		&promotion.PromotedBy,
		&promotedAt,
		&rolledBackBy,
		&rolledBackAt,
		&promotion.RollbackReason,
	); err != nil {
		return LearningPromotion{}, err
	}

	var err error
	promotion.SupersedesPromotionID = nullableInt64Ptr(supersedesPromotionID)
	promotion.PromotedAt, err = parseTime(promotedAt)
	if err != nil {
		return LearningPromotion{}, err
	}
	promotion.RolledBackBy = rolledBackBy.String
	promotion.RolledBackAt, err = parseNullableTime(rolledBackAt)
	if err != nil {
		return LearningPromotion{}, err
	}
	return promotion, nil
}

func scanRuntimeState(row interface{ Scan(...any) error }) (RuntimeState, error) {
	var state RuntimeState
	var readyAt sql.NullString
	var startedAt string
	var lastHeartbeatAt string
	var updatedAt string
	if err := row.Scan(
		&state.SingletonKey,
		&state.BootID,
		&state.Status,
		&state.PID,
		&startedAt,
		&readyAt,
		&lastHeartbeatAt,
		&state.LastShutdownReason,
		&state.LastError,
		&updatedAt,
	); err != nil {
		return RuntimeState{}, err
	}

	var err error
	state.StartedAt, err = parseTime(startedAt)
	if err != nil {
		return RuntimeState{}, err
	}
	state.ReadyAt, err = parseNullableTime(readyAt)
	if err != nil {
		return RuntimeState{}, err
	}
	state.LastHeartbeatAt, err = parseTime(lastHeartbeatAt)
	if err != nil {
		return RuntimeState{}, err
	}
	state.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return RuntimeState{}, err
	}
	return state, nil
}

func scanWorktreeLease(row interface{ Scan(...any) error }) (WorktreeLease, error) {
	var lease WorktreeLease
	var heartbeatAt string
	var releasedAt sql.NullString
	var cleanedUpAt sql.NullString
	var createdAt string
	var updatedAt string
	if err := row.Scan(
		&lease.ID,
		&lease.ProjectID,
		&lease.TaskID,
		&lease.RunID,
		&lease.Mode,
		&lease.BranchName,
		&lease.WorktreePath,
		&lease.RepoRoot,
		&lease.State,
		&heartbeatAt,
		&releasedAt,
		&cleanedUpAt,
		&createdAt,
		&updatedAt,
	); err != nil {
		return WorktreeLease{}, err
	}

	var err error
	lease.HeartbeatAt, err = parseTime(heartbeatAt)
	if err != nil {
		return WorktreeLease{}, err
	}
	lease.ReleasedAt, err = parseNullableTime(releasedAt)
	if err != nil {
		return WorktreeLease{}, err
	}
	lease.CleanedUpAt, err = parseNullableTime(cleanedUpAt)
	if err != nil {
		return WorktreeLease{}, err
	}
	lease.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return WorktreeLease{}, err
	}
	lease.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return WorktreeLease{}, err
	}
	return lease, nil
}

func scanProjectionFreshness(row interface{ Scan(...any) error }) (ProjectionFreshness, error) {
	var record ProjectionFreshness
	var refreshedAt string
	var updatedAt string
	if err := row.Scan(
		&record.Surface,
		&record.Status,
		&refreshedAt,
		&record.DetailsJSON,
		&updatedAt,
	); err != nil {
		return ProjectionFreshness{}, err
	}

	var err error
	record.RefreshedAt, err = parseTime(refreshedAt)
	if err != nil {
		return ProjectionFreshness{}, err
	}
	record.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return ProjectionFreshness{}, err
	}
	return record, nil
}

func scanEvent(rows *sql.Rows) (runtimeevents.Record, error) {
	var record runtimeevents.Record
	var streamType string
	var eventType string
	var projectID sql.NullInt64
	var taskID sql.NullInt64
	var runID sql.NullInt64
	var payload string
	var occurredAt string
	if err := rows.Scan(
		&record.ID,
		&streamType,
		&record.StreamID,
		&eventType,
		&record.Version,
		&record.Scope,
		&projectID,
		&taskID,
		&runID,
		&payload,
		&occurredAt,
	); err != nil {
		return runtimeevents.Record{}, err
	}

	parsed, err := parseTime(occurredAt)
	if err != nil {
		return runtimeevents.Record{}, err
	}

	record.StreamType = runtimeevents.StreamType(streamType)
	record.Type = runtimeevents.Type(eventType)
	record.ProjectID = nullableInt64Ptr(projectID)
	record.TaskID = nullableInt64Ptr(taskID)
	record.RunID = nullableInt64Ptr(runID)
	record.Payload = []byte(payload)
	record.OccurredAt = parsed
	return record, nil
}

func getRuntimeStateTx(ctx context.Context, tx *sql.Tx) (RuntimeState, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT
			singleton_key,
			boot_id,
			status,
			pid,
			started_at,
			ready_at,
			last_heartbeat_at,
			last_shutdown_reason,
			last_error,
			updated_at
		FROM runtime_state
		WHERE singleton_key = ?
	`, runtimeStateSingletonKey)
	return scanRuntimeState(row)
}

func getRuntimeStateForBootTx(ctx context.Context, tx *sql.Tx, expectedBootID string) (RuntimeState, error) {
	current, err := getRuntimeStateTx(ctx, tx)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) && expectedBootID != "" {
			return RuntimeState{}, ErrRuntimeStateBootMismatch
		}
		return RuntimeState{}, err
	}
	if expectedBootID != "" && current.BootID != expectedBootID {
		return RuntimeState{}, ErrRuntimeStateBootMismatch
	}
	return current, nil
}

func incidentStatusEvent(previousStatus string, status string, reason string) (runtimeevents.Type, any, bool) {
	switch status {
	case "resolved":
		return runtimeevents.EventIncidentResolved, runtimeevents.IncidentResolvedPayload{
			PreviousStatus: previousStatus,
			Status:         status,
			Reason:         reason,
		}, true
	case "escalated":
		return runtimeevents.EventIncidentEscalated, runtimeevents.IncidentEscalatedPayload{
			PreviousStatus: previousStatus,
			Status:         status,
			Reason:         reason,
		}, true
	default:
		return "", nil, false
	}
}

func mapWorktreeLeaseError(err error) error {
	if strings.Contains(err.Error(), "idx_worktree_leases_active_task") ||
		strings.Contains(err.Error(), "idx_worktree_leases_active_branch") ||
		strings.Contains(err.Error(), "idx_worktree_leases_active_path") ||
		strings.Contains(err.Error(), "UNIQUE constraint failed: worktree_leases.project_id, worktree_leases.task_id") ||
		strings.Contains(err.Error(), "UNIQUE constraint failed: worktree_leases.branch_name") ||
		strings.Contains(err.Error(), "UNIQUE constraint failed: worktree_leases.worktree_path") {
		return fmt.Errorf("%w: %v", ErrWorktreeLeaseConflict, err)
	}
	return err
}

func mapTaskIntakeError(err error) error {
	if strings.Contains(err.Error(), "idx_task_intakes_source_dedup") ||
		strings.Contains(err.Error(), "UNIQUE constraint failed: task_intakes.source, task_intakes.dedup_key") {
		return fmt.Errorf("%w: %v", ErrTaskIntakeConflict, err)
	}
	return err
}

func parseTime(value string) (time.Time, error) {
	formats := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.000000000Z",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
	}
	for _, f := range formats {
		if t, err := time.Parse(f, value); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("cannot parse %q as a known time format", value)
}

func parseNullableTime(value sql.NullString) (*time.Time, error) {
	if !value.Valid || value.String == "" {
		return nil, nil
	}
	parsed, err := parseTime(value.String)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}

func formatTime(value time.Time) string {
	return value.UTC().Format("2006-01-02T15:04:05.000000000Z")
}

func nullableInt64Ptr(value sql.NullInt64) *int64 {
	if !value.Valid {
		return nil
	}
	ptr := new(int64)
	*ptr = value.Int64
	return ptr
}

func cloneInt64Ptr(value *int64) *int64 {
	if value == nil {
		return nil
	}
	ptr := new(int64)
	*ptr = *value
	return ptr
}

func decodeStringList(raw string) []string {
	var values []string
	if err := json.Unmarshal([]byte(raw), &values); err != nil {
		return nil
	}
	return values
}

func normalizeArtifactsJSON(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "[]"
	}
	return value
}

func normalizeDetailsJSON(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "{}"
	}
	return value
}

func isMissingTaskFollowUpColumns(err error) bool {
	if err == nil {
		return false
	}
	message := err.Error()
	return strings.Contains(message, "has no column named follow_up_obligation_id") ||
		strings.Contains(message, "has no column named follow_up_occurrence_key")
}

func isMissingTaskAcceptanceCriteriaColumn(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), "has no column named acceptance_criteria_json")
}

func isMissingTaskExecutionIntentColumns(err error) bool {
	if err == nil {
		return false
	}
	message := err.Error()
	return strings.Contains(message, "has no column named execution_intent") ||
		strings.Contains(message, "has no column named execution_intent_source")
}

func hasTaskFollowUpProvenance(params CreateTaskParams) bool {
	return params.FollowUpObligationID != nil || strings.TrimSpace(params.FollowUpOccurrenceKey) != ""
}

func hasTaskExecutionIntent(params CreateTaskParams) bool {
	return strings.TrimSpace(params.ExecutionIntent) != "" || strings.TrimSpace(params.ExecutionIntentSource) != ""
}

func nullInt64(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}

func nullIfEmpty(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func nullTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return formatTime(*value)
}

func defaultString(value string, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback
	}
	return value
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func stringOrDefault(value sql.NullString, fallback string) string {
	if value.Valid && value.String != "" {
		return value.String
	}
	return fallback
}

func normalizeCreateMemoryEntryParams(params CreateMemoryEntryParams) (CreateMemoryEntryParams, error) {
	params.EntryType = strings.ToLower(strings.TrimSpace(params.EntryType))
	params.VisibilityScope = strings.ToLower(strings.TrimSpace(params.VisibilityScope))
	params.RetentionClass = strings.ToLower(strings.TrimSpace(params.RetentionClass))
	params.Summary = strings.TrimSpace(params.Summary)
	params.Content = strings.TrimSpace(params.Content)
	params.MetadataJSON = strings.TrimSpace(params.MetadataJSON)

	if params.WorkspaceID <= 0 {
		return CreateMemoryEntryParams{}, fmt.Errorf("workspace ID is required")
	}
	if params.EntryType == "" {
		return CreateMemoryEntryParams{}, fmt.Errorf("memory entry type is required")
	}
	if params.VisibilityScope == "" {
		return CreateMemoryEntryParams{}, fmt.Errorf("memory visibility scope is required")
	}
	if params.RetentionClass == "" {
		return CreateMemoryEntryParams{}, fmt.Errorf("memory retention class is required")
	}
	if params.Content == "" {
		return CreateMemoryEntryParams{}, fmt.Errorf("memory content is required")
	}
	if params.MetadataJSON == "" {
		params.MetadataJSON = `{}`
	}
	if !json.Valid([]byte(params.MetadataJSON)) {
		return CreateMemoryEntryParams{}, fmt.Errorf("invalid memory metadata JSON")
	}

	return params, nil
}

func (store *Store) CreateTaskMessage(ctx context.Context, params CreateTaskMessageParams) (TaskMessage, error) {
	now := store.now()
	payload := strings.TrimSpace(params.Payload)
	if payload == "" {
		payload = "{}"
	}
	result, err := store.db.ExecContext(ctx,
		`INSERT INTO task_messages (task_id, from_run_id, to_run_id, message_type, payload, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		params.TaskID, nullInt64(params.FromRunID), nullInt64(params.ToRunID),
		strings.TrimSpace(params.MessageType), payload, formatTime(now))
	if err != nil {
		return TaskMessage{}, err
	}
	id, _ := result.LastInsertId()
	return TaskMessage{ID: id, TaskID: params.TaskID, FromRunID: params.FromRunID,
		ToRunID: params.ToRunID, MessageType: params.MessageType, Payload: payload,
		CreatedAt: now}, nil
}

func (store *Store) ListTaskMessages(ctx context.Context, params ListTaskMessagesParams) ([]TaskMessage, error) {
	rows, err := store.db.QueryContext(ctx,
		`SELECT id, task_id, from_run_id, to_run_id, message_type, payload, created_at
		 FROM task_messages WHERE task_id = ? ORDER BY created_at ASC, id ASC`, params.TaskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var messages []TaskMessage
	for rows.Next() {
		var msg TaskMessage
		var fromRunID, toRunID sql.NullInt64
		var createdAt string
		if err := rows.Scan(&msg.ID, &msg.TaskID, &fromRunID, &toRunID, &msg.MessageType, &msg.Payload, &createdAt); err != nil {
			return nil, err
		}
		if fromRunID.Valid {
			msg.FromRunID = &fromRunID.Int64
		}
		if toRunID.Valid {
			msg.ToRunID = &toRunID.Int64
		}
		msg.CreatedAt, _ = parseTime(createdAt)
		messages = append(messages, msg)
	}
	return messages, rows.Err()
}

func (store *Store) UpdateCompanionDisplay(ctx context.Context, params UpdateCompanionDisplayParams) (Companion, error) {
	now := store.now()
	result, err := store.db.ExecContext(ctx,
		`UPDATE companions SET display_name = ?, icon = ?, color = ?, updated_at = ? WHERE id = ?`,
		params.DisplayName, params.Icon, params.Color, formatTime(now), params.CompanionID)
	if err != nil {
		return Companion{}, err
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return Companion{}, fmt.Errorf("companion not found")
	}
	return store.GetCompanionByID(ctx, params.CompanionID)
}

func (store *Store) CreateTaskComment(ctx context.Context, params CreateTaskCommentParams) (TaskComment, error) {
	now := store.now()
	result, err := store.db.ExecContext(ctx,
		`INSERT INTO task_comments (task_id, author_companion_id, body, created_at) VALUES (?, ?, ?, ?)`,
		params.TaskID, nullInt64(params.AuthorCompanionID), params.Body, formatTime(now))
	if err != nil {
		return TaskComment{}, err
	}
	id, _ := result.LastInsertId()
	return TaskComment{ID: id, TaskID: params.TaskID, AuthorCompanionID: params.AuthorCompanionID, Body: params.Body, CreatedAt: now}, nil
}

func clampPagination(limit, offset int) (int, int) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

func (store *Store) ListTaskComments(ctx context.Context, params ListTaskCommentsParams) ([]TaskComment, error) {
	limit, offset := clampPagination(params.Limit, params.Offset)
	rows, err := store.db.QueryContext(ctx,
		`SELECT id, task_id, author_companion_id, body, created_at FROM task_comments WHERE task_id = ? ORDER BY created_at ASC, id ASC LIMIT ? OFFSET ?`,
		params.TaskID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var comments []TaskComment
	for rows.Next() {
		var comment TaskComment
		var authorCompanionID sql.NullInt64
		var createdAt string
		if err := rows.Scan(&comment.ID, &comment.TaskID, &authorCompanionID, &comment.Body, &createdAt); err != nil {
			return nil, err
		}
		if authorCompanionID.Valid {
			comment.AuthorCompanionID = &authorCompanionID.Int64
		}
		comment.CreatedAt, _ = parseTime(createdAt)
		comments = append(comments, comment)
	}
	return comments, rows.Err()
}

func (store *Store) CreateTaskCommentMention(ctx context.Context, params CreateTaskCommentMentionParams) (TaskCommentMention, error) {
	_, err := store.db.ExecContext(ctx,
		`INSERT INTO task_comment_mentions (comment_id, mentioned_companion_id) VALUES (?, ?)`,
		params.CommentID, params.MentionedCompanionID)
	if err != nil {
		return TaskCommentMention{}, err
	}
	return TaskCommentMention{CommentID: params.CommentID, MentionedCompanionID: params.MentionedCompanionID}, nil
}

func (store *Store) ListTaskCommentMentions(ctx context.Context, params ListTaskCommentMentionsParams) ([]TaskCommentMention, error) {
	rows, err := store.db.QueryContext(ctx,
		`SELECT comment_id, mentioned_companion_id FROM task_comment_mentions WHERE comment_id = ?`,
		params.CommentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var mentions []TaskCommentMention
	for rows.Next() {
		var mention TaskCommentMention
		if err := rows.Scan(&mention.CommentID, &mention.MentionedCompanionID); err != nil {
			return nil, err
		}
		mentions = append(mentions, mention)
	}
	return mentions, rows.Err()
}

func (store *Store) CreateTaskBlocker(ctx context.Context, params CreateTaskBlockerParams) (TaskBlocker, error) {
	now := store.now()
	result, err := store.db.ExecContext(ctx,
		`INSERT INTO task_blockers (task_id, author_companion_id, summary, details, status, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		params.TaskID, nullInt64(params.AuthorCompanionID), params.Summary, params.Details, "open", formatTime(now))
	if err != nil {
		return TaskBlocker{}, err
	}
	id, _ := result.LastInsertId()
	return TaskBlocker{ID: id, TaskID: params.TaskID, AuthorCompanionID: params.AuthorCompanionID, Summary: params.Summary, Details: params.Details, Status: "open", CreatedAt: now}, nil
}

func (store *Store) ResolveTaskBlocker(ctx context.Context, params ResolveTaskBlockerParams) (TaskBlocker, error) {
	now := store.now()
	_, err := store.db.ExecContext(ctx,
		`UPDATE task_blockers SET status = 'resolved', resolved_at = ?, resolved_by_companion_id = ? WHERE id = ?`,
		formatTime(now), nullInt64(params.ResolvedByCompanionID), params.BlockerID)
	if err != nil {
		return TaskBlocker{}, err
	}
	row := store.db.QueryRowContext(ctx,
		`SELECT id, task_id, author_companion_id, summary, details, status, created_at, resolved_at, resolved_by_companion_id FROM task_blockers WHERE id = ?`,
		params.BlockerID)
	var b TaskBlocker
	var authorID, resolvedByID sql.NullInt64
	var resolvedAt sql.NullString
	var createdAt string
	if err := row.Scan(&b.ID, &b.TaskID, &authorID, &b.Summary, &b.Details, &b.Status, &createdAt, &resolvedAt, &resolvedByID); err != nil {
		return TaskBlocker{}, err
	}
	if authorID.Valid {
		b.AuthorCompanionID = &authorID.Int64
	}
	if resolvedByID.Valid {
		b.ResolvedByCompanionID = &resolvedByID.Int64
	}
	b.CreatedAt, _ = parseTime(createdAt)
	if resolvedAt.Valid {
		t, _ := parseTime(resolvedAt.String)
		b.ResolvedAt = &t
	}
	return b, nil
}

func (store *Store) ListTaskBlockers(ctx context.Context, params ListTaskBlockersParams) ([]TaskBlocker, error) {
	limit, offset := clampPagination(params.Limit, params.Offset)
	query := `SELECT id, task_id, author_companion_id, summary, details, status, created_at, resolved_at, resolved_by_companion_id FROM task_blockers`
	var args []any
	if params.TaskID > 0 {
		query += ` WHERE task_id = ?`
		args = append(args, params.TaskID)
	}
	query += ` ORDER BY created_at ASC, id ASC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)

	rows, err := store.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var blockers []TaskBlocker
	for rows.Next() {
		var blocker TaskBlocker
		var authorCompanionID, resolvedByCompanionID sql.NullInt64
		var createdAt string
		var resolvedAt sql.NullString
		if err := rows.Scan(&blocker.ID, &blocker.TaskID, &authorCompanionID, &blocker.Summary, &blocker.Details, &blocker.Status, &createdAt, &resolvedAt, &resolvedByCompanionID); err != nil {
			return nil, err
		}
		if authorCompanionID.Valid {
			blocker.AuthorCompanionID = &authorCompanionID.Int64
		}
		if resolvedByCompanionID.Valid {
			blocker.ResolvedByCompanionID = &resolvedByCompanionID.Int64
		}
		blocker.CreatedAt, _ = parseTime(createdAt)
		if resolvedAt.Valid && resolvedAt.String != "" {
			if t, err := parseTime(resolvedAt.String); err == nil {
				blocker.ResolvedAt = &t
			}
		}
		blockers = append(blockers, blocker)
	}
	return blockers, rows.Err()
}

func (store *Store) CreateTeamTask(ctx context.Context, params CreateTeamTaskParams) (TeamTask, error) {
	now := store.now()
	policy := strings.TrimSpace(params.ConvergencePolicy)
	if policy == "" {
		policy = "consensus_required"
	}
	_, err := store.db.ExecContext(ctx,
		`INSERT INTO team_tasks (task_id, convergence_policy, created_at) VALUES (?, ?, ?)`,
		params.TaskID, policy, formatTime(now))
	if err != nil {
		return TeamTask{}, err
	}
	return TeamTask{TaskID: params.TaskID, ConvergencePolicy: policy, CreatedAt: now}, nil
}

func (store *Store) GetTeamTask(ctx context.Context, taskID int64) (TeamTask, error) {
	row := store.db.QueryRowContext(ctx,
		`SELECT task_id, convergence_policy, created_at FROM team_tasks WHERE task_id = ?`, taskID)
	var tt TeamTask
	var createdAt string
	if err := row.Scan(&tt.TaskID, &tt.ConvergencePolicy, &createdAt); err != nil {
		return TeamTask{}, err
	}
	tt.CreatedAt, _ = parseTime(createdAt)
	return tt, nil
}

func (store *Store) UpdateTeamTaskConvergencePolicy(ctx context.Context, taskID int64, policy string) error {
	_, err := store.db.ExecContext(ctx,
		`UPDATE team_tasks SET convergence_policy = ? WHERE task_id = ?`,
		strings.TrimSpace(policy), taskID)
	return err
}

func (store *Store) FinishRunOnly(ctx context.Context, runID int64, runStatus string, summary string, artifactsJSON string) (Run, error) {
	now := store.now()
	var run Run
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		currentRun, err := store.getRunTx(ctx, tx, runID)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE runs
			SET status = ?, finished_at = ?, summary = ?, terminal_reason = ?, artifacts_json = ?
			WHERE id = ?
		`, runStatus, formatTime(now), summary, "", normalizeArtifactsJSON(artifactsJSON), runID); err != nil {
			return err
		}
		if err := releaseActiveWorktreeLeaseByTaskRunTx(ctx, tx, currentRun.TaskID, currentRun.ID, now); err != nil {
			return err
		}
		run = currentRun
		run.Status = runStatus
		run.FinishedAt = &now
		run.Summary = summary
		run.TerminalReason = ""
		run.ArtifactsJSON = normalizeArtifactsJSON(artifactsJSON)
		return nil
	})
	return run, err
}
