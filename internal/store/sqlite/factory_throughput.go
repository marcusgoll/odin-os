package sqlite

import (
	"context"
	"database/sql"
	"time"
)

type FactoryRun struct {
	ID           int64
	WorkItemID   int64
	LaneType     string
	CurrentStage string
	Status       string
	CreatedAt    time.Time
	UpdatedAt    time.Time
	CompletedAt  *time.Time
	RetryCount   int
}

type FactoryStage struct {
	LaneType             string
	StageName            string
	SequenceOrder        int
	MaxActive            int
	DelegationTemplateID string
	AutoAdvance          bool
	RetryPolicy          string
}

type FactoryDelegation struct {
	ID           int64
	FactoryRunID int64
	Stage        string
	DelegationID *int64
	StartedAt    *time.Time
	CompletedAt  *time.Time
	Outcome      string
}

type FactoryEvent struct {
	ID           int64
	FactoryRunID int64
	EventType    string
	Payload      string
	OccurredAt   time.Time
	ProcessedAt  *time.Time
}

type CreateFactoryRunParams struct {
	WorkItemID   int64
	LaneType     string
	CurrentStage string
	Status       string
}

type UpdateFactoryRunStatusParams struct {
	ID           int64
	CurrentStage string
	Status       string
	CompletedAt  *time.Time
	RetryCount   int
}

type CreateFactoryDelegationParams struct {
	FactoryRunID int64
	Stage        string
	DelegationID *int64
}

type UpdateFactoryDelegationCompletedParams struct {
	ID          int64
	Outcome     string
	CompletedAt time.Time
}

type CreateFactoryEventParams struct {
	FactoryRunID int64
	EventType    string
	Payload      string
	OccurredAt   time.Time
}

type factoryScanner interface {
	Scan(dest ...any) error
}

func scanFactoryRun(scanner factoryScanner) (FactoryRun, error) {
	var run FactoryRun
	var completedAt sql.NullString
	var createdAt, updatedAt string
	if err := scanner.Scan(
		&run.ID,
		&run.WorkItemID,
		&run.LaneType,
		&run.CurrentStage,
		&run.Status,
		&createdAt,
		&updatedAt,
		&completedAt,
		&run.RetryCount,
	); err != nil {
		return FactoryRun{}, err
	}
	var err error
	run.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return FactoryRun{}, err
	}
	run.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return FactoryRun{}, err
	}
	run.CompletedAt, err = parseNullableTime(completedAt)
	if err != nil {
		return FactoryRun{}, err
	}
	return run, nil
}

func scanFactoryStage(scanner factoryScanner) (FactoryStage, error) {
	var stage FactoryStage
	var autoAdvance int
	var delegationTemplateID sql.NullString
	if err := scanner.Scan(
		&stage.LaneType,
		&stage.StageName,
		&stage.SequenceOrder,
		&stage.MaxActive,
		&delegationTemplateID,
		&autoAdvance,
		&stage.RetryPolicy,
	); err != nil {
		return FactoryStage{}, err
	}
	stage.AutoAdvance = autoAdvance != 0
	stage.DelegationTemplateID = delegationTemplateID.String
	return stage, nil
}

func scanFactoryDelegation(scanner factoryScanner) (FactoryDelegation, error) {
	var del FactoryDelegation
	var delegationID sql.NullInt64
	var startedAt, completedAt sql.NullString
	if err := scanner.Scan(
		&del.ID,
		&del.FactoryRunID,
		&del.Stage,
		&delegationID,
		&startedAt,
		&completedAt,
		&del.Outcome,
	); err != nil {
		return FactoryDelegation{}, err
	}
	del.DelegationID = nullableInt64Ptr(delegationID)
	var err error
	del.StartedAt, err = parseNullableTime(startedAt)
	if err != nil {
		return FactoryDelegation{}, err
	}
	del.CompletedAt, err = parseNullableTime(completedAt)
	if err != nil {
		return FactoryDelegation{}, err
	}
	return del, nil
}

func scanFactoryEvent(scanner factoryScanner) (FactoryEvent, error) {
	var evt FactoryEvent
	var processedAt sql.NullString
	var occurredAt string
	if err := scanner.Scan(
		&evt.ID,
		&evt.FactoryRunID,
		&evt.EventType,
		&evt.Payload,
		&occurredAt,
		&processedAt,
	); err != nil {
		return FactoryEvent{}, err
	}
	var err error
	evt.OccurredAt, err = parseTime(occurredAt)
	if err != nil {
		return FactoryEvent{}, err
	}
	evt.ProcessedAt, err = parseNullableTime(processedAt)
	if err != nil {
		return FactoryEvent{}, err
	}
	return evt, nil
}

func (store *Store) CreateFactoryRun(ctx context.Context, params CreateFactoryRunParams) (FactoryRun, error) {
	now := store.now()
	var run FactoryRun
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			INSERT INTO factory_runs (work_item_id, lane_type, current_stage, status, created_at, updated_at, retry_count)
			VALUES (?, ?, ?, ?, ?, ?, 0)
		`, params.WorkItemID, params.LaneType, params.CurrentStage, params.Status, formatTime(now), formatTime(now))
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		run = FactoryRun{
			ID: id, WorkItemID: params.WorkItemID, LaneType: params.LaneType,
			CurrentStage: params.CurrentStage, Status: params.Status,
			CreatedAt: now, UpdatedAt: now, RetryCount: 0,
		}
		return nil
	})
	return run, err
}

func (store *Store) GetFactoryRun(ctx context.Context, id int64) (FactoryRun, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT id, work_item_id, lane_type, current_stage, status, created_at, updated_at, completed_at, retry_count
		FROM factory_runs WHERE id = ?
	`, id)
	return scanFactoryRun(row)
}

func (store *Store) GetFactoryRunByWorkItem(ctx context.Context, workItemID int64) (FactoryRun, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT id, work_item_id, lane_type, current_stage, status, created_at, updated_at, completed_at, retry_count
		FROM factory_runs WHERE work_item_id = ?
	`, workItemID)
	return scanFactoryRun(row)
}

func (store *Store) UpdateFactoryRunStatus(ctx context.Context, params UpdateFactoryRunStatusParams) (FactoryRun, error) {
	now := store.now()
	var completedAt *string
	if params.CompletedAt != nil {
		f := formatTime(*params.CompletedAt)
		completedAt = &f
	}
	var run FactoryRun
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			UPDATE factory_runs
			SET current_stage = ?, status = ?, updated_at = ?, completed_at = ?, retry_count = ?
			WHERE id = ?
		`, params.CurrentStage, params.Status, formatTime(now), completedAt, params.RetryCount, params.ID)
		if err != nil {
			return err
		}
		run, err = store.getFactoryRunTx(ctx, tx, params.ID)
		return err
	})
	return run, err
}

func (store *Store) getFactoryRunTx(ctx context.Context, tx *sql.Tx, id int64) (FactoryRun, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT id, work_item_id, lane_type, current_stage, status, created_at, updated_at, completed_at, retry_count
		FROM factory_runs WHERE id = ?
	`, id)
	return scanFactoryRun(row)
}

func (store *Store) ListFactoryRunsByStatus(ctx context.Context, status string) ([]FactoryRun, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT id, work_item_id, lane_type, current_stage, status, created_at, updated_at, completed_at, retry_count
		FROM factory_runs WHERE status = ? ORDER BY created_at ASC
	`, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanFactoryRuns(rows)
}

func (store *Store) ListFactoryRunsReadyForAdvancement(ctx context.Context) ([]FactoryRun, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT id, work_item_id, lane_type, current_stage, status, created_at, updated_at, completed_at, retry_count
		FROM factory_runs
		WHERE status IN ('queued', 'waiting')
		ORDER BY created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanFactoryRuns(rows)
}

func scanFactoryRuns(rows *sql.Rows) ([]FactoryRun, error) {
	var runs []FactoryRun
	for rows.Next() {
		run, err := scanFactoryRun(rows)
		if err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, rows.Err()
}

func (store *Store) CountFactoryRunsByStatus(ctx context.Context, status string) (int, error) {
	var count int
	err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM factory_runs WHERE status = ?`, status).Scan(&count)
	return count, err
}

func (store *Store) CountActiveFactoryRuns(ctx context.Context) (int, error) {
	var count int
	err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM factory_runs WHERE status = 'active'`).Scan(&count)
	return count, err
}

func (store *Store) GetFactoryStages(ctx context.Context, laneType string) ([]FactoryStage, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT lane_type, stage_name, sequence_order, max_active, delegation_template_id, auto_advance, retry_policy
		FROM factory_stages
		WHERE lane_type = ?
		ORDER BY sequence_order ASC
	`, laneType)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var stages []FactoryStage
	for rows.Next() {
		stage, err := scanFactoryStage(rows)
		if err != nil {
			return nil, err
		}
		stages = append(stages, stage)
	}
	return stages, rows.Err()
}

func (store *Store) GetFactoryStage(ctx context.Context, laneType, stageName string) (FactoryStage, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT lane_type, stage_name, sequence_order, max_active, delegation_template_id, auto_advance, retry_policy
		FROM factory_stages
		WHERE lane_type = ? AND stage_name = ?
	`, laneType, stageName)
	return scanFactoryStage(row)
}

func (store *Store) CreateFactoryDelegation(ctx context.Context, params CreateFactoryDelegationParams) (FactoryDelegation, error) {
	now := store.now()
	var delID *int64
	if params.DelegationID != nil {
		delID = params.DelegationID
	}
	var delegation FactoryDelegation
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			INSERT INTO factory_delegations (factory_run_id, stage, delegation_id, started_at)
			VALUES (?, ?, ?, ?)
		`, params.FactoryRunID, params.Stage, delID, formatTime(now))
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		delegation = FactoryDelegation{
			ID: id, FactoryRunID: params.FactoryRunID, Stage: params.Stage,
			DelegationID: delID, StartedAt: &now,
		}
		return nil
	})
	return delegation, err
}

func (store *Store) UpdateFactoryDelegationCompleted(ctx context.Context, id int64, outcome string, completedAt time.Time) (FactoryDelegation, error) {
	var delegation FactoryDelegation
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			UPDATE factory_delegations
			SET completed_at = ?, outcome = ?
			WHERE id = ?
		`, formatTime(completedAt), outcome, id)
		if err != nil {
			return err
		}
		row := tx.QueryRowContext(ctx, `
			SELECT id, factory_run_id, stage, delegation_id, started_at, completed_at, outcome
			FROM factory_delegations WHERE id = ?
		`, id)
		delegation, err = scanFactoryDelegation(row)
		return err
	})
	return delegation, err
}

func (store *Store) CountActiveFactoryDelegationsByStage(ctx context.Context, stage string) (int, error) {
	var count int
	err := store.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM factory_delegations WHERE stage = ? AND completed_at IS NULL
	`, stage).Scan(&count)
	return count, err
}

func (store *Store) CreateFactoryEvent(ctx context.Context, params CreateFactoryEventParams) (FactoryEvent, error) {
	var evt FactoryEvent
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			INSERT INTO factory_events (factory_run_id, event_type, payload, occurred_at)
			VALUES (?, ?, ?, ?)
		`, params.FactoryRunID, params.EventType, params.Payload, formatTime(params.OccurredAt))
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		evt = FactoryEvent{
			ID: id, FactoryRunID: params.FactoryRunID, EventType: params.EventType,
			Payload: params.Payload, OccurredAt: params.OccurredAt,
		}
		return nil
	})
	return evt, err
}

func (store *Store) ListFactoryEventsByRun(ctx context.Context, runID int64) ([]FactoryEvent, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT id, factory_run_id, event_type, payload, occurred_at, processed_at
		FROM factory_events
		WHERE factory_run_id = ?
		ORDER BY occurred_at ASC
	`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []FactoryEvent
	for rows.Next() {
		evt, err := scanFactoryEvent(rows)
		if err != nil {
			return nil, err
		}
		events = append(events, evt)
	}
	return events, rows.Err()
}

func (store *Store) ListApprovedIntakeItemsWithoutFactoryRun(ctx context.Context) ([]IntakeItem, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT i.id, i.workspace_id, i.source_family, i.external_object_id, i.event_kind, i.subject, i.dedupe_key, i.dedupe_recipe_version, i.source_facts_json, i.status, i.scope, i.scope_key, i.summary, i.created_at, i.updated_at
		FROM intake_items i
		WHERE i.status = 'approved'
		  AND NOT EXISTS (
			  SELECT 1 FROM factory_runs fr
			  WHERE fr.work_item_id IN (
				  SELECT t.id FROM tasks t WHERE t.key = 'intake-review-' || i.id
			  )
		  )
		ORDER BY i.created_at ASC
		LIMIT 10
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []IntakeItem
	for rows.Next() {
		item, err := scanIntakeItem(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
