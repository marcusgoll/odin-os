package sqlite

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	runtimeevents "odin-os/internal/runtime/events"
)

func generateSnapshotKey(objectType string, objectID int64) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return fmt.Sprintf("snap-%d-%s-%d-%s", time.Now().Unix(), objectType, objectID, hex.EncodeToString(b))
}

type snapshotScanner interface {
	Scan(dest ...any) error
}

func scanSnapshot(scanner snapshotScanner) (Snapshot, error) {
	var snap Snapshot
	var initiativeID sql.NullInt64
	var capturedAt, createdAt string
	if err := scanner.Scan(
		&snap.ID,
		&snap.SnapshotKey,
		&snap.WorkspaceID,
		&initiativeID,
		&snap.Scope,
		&snap.ScopeKey,
		&snap.ObjectType,
		&snap.ObjectID,
		&snap.ObjectKey,
		&snap.Kind,
		&snap.TriggeredBy,
		&snap.Status,
		&snap.Summary,
		&capturedAt,
		&createdAt,
	); err != nil {
		return Snapshot{}, err
	}
	snap.InitiativeID = nullableInt64Ptr(initiativeID)
	var err error
	snap.CapturedAt, err = parseTime(capturedAt)
	if err != nil {
		return Snapshot{}, err
	}
	snap.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return Snapshot{}, err
	}
	return snap, nil
}

func (store *Store) CreateSnapshot(ctx context.Context, params CreateSnapshotParams) (Snapshot, error) {
	now := store.now()
	key := params.SnapshotKey
	if key == "" {
		key = generateSnapshotKey(params.ObjectType, params.ObjectID)
	}
	status := params.Status
	if status == "" {
		status = "active"
	}
	capturedAt := params.CapturedAt
	if capturedAt.IsZero() {
		capturedAt = now
	}
	scopeKey := params.ScopeKey

	var snap Snapshot
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			INSERT INTO snapshots (
				snapshot_key, workspace_id, initiative_id, scope, scope_key,
				object_type, object_id, object_key, kind, triggered_by,
				status, summary, captured_at, created_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			key, params.WorkspaceID, nullInt64(params.InitiativeID), params.Scope, scopeKey,
			params.ObjectType, params.ObjectID, params.ObjectKey, params.Kind, params.TriggeredBy,
			status, params.Summary, formatTime(capturedAt), formatTime(now),
		)
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		snap = Snapshot{
			ID: id, SnapshotKey: key, WorkspaceID: params.WorkspaceID,
			InitiativeID: params.InitiativeID, Scope: params.Scope, ScopeKey: scopeKey,
			ObjectType: params.ObjectType, ObjectID: params.ObjectID, ObjectKey: params.ObjectKey,
			Kind: params.Kind, TriggeredBy: params.TriggeredBy,
			Status: status, Summary: params.Summary,
			CapturedAt: capturedAt, CreatedAt: now,
		}
		return nil
	})
	return snap, err
}

func (store *Store) GetSnapshotByKey(ctx context.Context, key string) (Snapshot, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT id, snapshot_key, workspace_id, initiative_id, scope, scope_key,
			object_type, object_id, object_key, kind, triggered_by,
			status, summary, captured_at, created_at
		FROM snapshots WHERE snapshot_key = ?
	`, key)
	return scanSnapshot(row)
}

func (store *Store) GetSnapshotByID(ctx context.Context, id int64) (Snapshot, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT id, snapshot_key, workspace_id, initiative_id, scope, scope_key,
			object_type, object_id, object_key, kind, triggered_by,
			status, summary, captured_at, created_at
		FROM snapshots WHERE id = ?
	`, id)
	return scanSnapshot(row)
}

func (store *Store) ListSnapshots(ctx context.Context, params ListSnapshotsParams) ([]Snapshot, error) {
	var conditions []string
	var args []any

	if params.ObjectType != "" {
		conditions = append(conditions, "object_type = ?")
		args = append(args, params.ObjectType)
	}
	if params.ObjectID != 0 {
		conditions = append(conditions, "object_id = ?")
		args = append(args, params.ObjectID)
	}
	if params.InitiativeID != nil {
		conditions = append(conditions, "initiative_id = ?")
		args = append(args, *params.InitiativeID)
	}
	if params.Kind != "" {
		conditions = append(conditions, "kind = ?")
		args = append(args, params.Kind)
	}
	if params.Status != "" {
		conditions = append(conditions, "status = ?")
		args = append(args, params.Status)
	}

	query := `
		SELECT id, snapshot_key, workspace_id, initiative_id, scope, scope_key,
			object_type, object_id, object_key, kind, triggered_by,
			status, summary, captured_at, created_at
		FROM snapshots
	`
	if len(conditions) > 0 {
		query += " WHERE " + strings.Join(conditions, " AND ")
	}
	query += " ORDER BY captured_at DESC"
	if params.Limit > 0 {
		query += fmt.Sprintf(" LIMIT %d", params.Limit)
	}

	rows, err := store.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var snapshots []Snapshot
	for rows.Next() {
		s, err := scanSnapshot(rows)
		if err != nil {
			return nil, err
		}
		snapshots = append(snapshots, s)
	}
	return snapshots, rows.Err()
}

func scanSnapshots(rows *sql.Rows) ([]Snapshot, error) {
	var snaps []Snapshot
	for rows.Next() {
		snap, err := scanSnapshot(rows)
		if err != nil {
			return nil, err
		}
		snaps = append(snaps, snap)
	}
	return snaps, rows.Err()
}

func (store *Store) ArchiveSnapshot(ctx context.Context, key string) error {
	_, err := store.db.ExecContext(ctx, `
		UPDATE snapshots SET status = 'archived' WHERE snapshot_key = ?
	`, key)
	return err
}

func scanSnapshotEvent(scanner snapshotScanner) (SnapshotEvent, error) {
	var evt SnapshotEvent
	var occurredAt string
	if err := scanner.Scan(
		&evt.ID,
		&evt.SnapshotID,
		&evt.EventType,
		&evt.Actor,
		&evt.PayloadJSON,
		&occurredAt,
	); err != nil {
		return SnapshotEvent{}, err
	}
	var err error
	evt.OccurredAt, err = parseTime(occurredAt)
	if err != nil {
		return SnapshotEvent{}, err
	}
	return evt, nil
}

func (store *Store) CreateSnapshotEvent(ctx context.Context, params CreateSnapshotEventParams) (SnapshotEvent, error) {
	var evt SnapshotEvent
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			INSERT INTO snapshot_events (snapshot_id, event_type, actor, payload_json, occurred_at)
			VALUES (?, ?, ?, ?, ?)
		`, params.SnapshotID, params.EventType, params.Actor, params.PayloadJSON, formatTime(params.OccurredAt))
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		evt = SnapshotEvent{
			ID: id, SnapshotID: params.SnapshotID, EventType: params.EventType,
			Actor: params.Actor, PayloadJSON: params.PayloadJSON, OccurredAt: params.OccurredAt,
		}
		return nil
	})
	return evt, err
}

func (store *Store) ListSnapshotEvents(ctx context.Context, snapshotID int64) ([]SnapshotEvent, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT id, snapshot_id, event_type, actor, payload_json, occurred_at
		FROM snapshot_events
		WHERE snapshot_id = ?
		ORDER BY occurred_at ASC
	`, snapshotID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var evts []SnapshotEvent
	for rows.Next() {
		evt, err := scanSnapshotEvent(rows)
		if err != nil {
			return nil, err
		}
		evts = append(evts, evt)
	}
	return evts, rows.Err()
}

func scanSnapshotState(scanner snapshotScanner) (SnapshotState, error) {
	var state SnapshotState
	var capturedAt string
	if err := scanner.Scan(
		&state.ID,
		&state.SnapshotID,
		&state.StateJSON,
		&state.StateHash,
		&capturedAt,
	); err != nil {
		return SnapshotState{}, err
	}
	var err error
	state.CapturedAt, err = parseTime(capturedAt)
	if err != nil {
		return SnapshotState{}, err
	}
	return state, nil
}

func (store *Store) CreateSnapshotState(ctx context.Context, params CreateSnapshotStateParams) (SnapshotState, error) {
	var state SnapshotState
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			INSERT INTO snapshot_states (snapshot_id, state_json, state_hash, captured_at)
			VALUES (?, ?, ?, ?)
		`, params.SnapshotID, params.StateJSON, params.StateHash, formatTime(params.CapturedAt))
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		state = SnapshotState{
			ID: id, SnapshotID: params.SnapshotID,
			StateJSON: params.StateJSON, StateHash: params.StateHash,
			CapturedAt: params.CapturedAt,
		}
		return nil
	})
	return state, err
}

func (store *Store) GetSnapshotState(ctx context.Context, snapshotID int64) (SnapshotState, error) {
	row := store.db.QueryRowContext(ctx, `
		SELECT id, snapshot_id, state_json, state_hash, captured_at
		FROM snapshot_states WHERE snapshot_id = ?
	`, snapshotID)
	return scanSnapshotState(row)
}

func scanSnapshotDecision(scanner snapshotScanner) (SnapshotDecision, error) {
	var dec SnapshotDecision
	var decidedAt string
	if err := scanner.Scan(
		&dec.ID,
		&dec.SnapshotID,
		&dec.DecisionType,
		&dec.Outcome,
		&dec.Reasoning,
		&dec.Actor,
		&decidedAt,
	); err != nil {
		return SnapshotDecision{}, err
	}
	var err error
	dec.DecidedAt, err = parseTime(decidedAt)
	if err != nil {
		return SnapshotDecision{}, err
	}
	return dec, nil
}

func (store *Store) CreateSnapshotDecision(ctx context.Context, params CreateSnapshotDecisionParams) (SnapshotDecision, error) {
	var dec SnapshotDecision
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			INSERT INTO snapshot_decisions (snapshot_id, decision_type, outcome, reasoning, actor, decided_at)
			VALUES (?, ?, ?, ?, ?, ?)
		`, params.SnapshotID, params.DecisionType, params.Outcome, params.Reasoning, params.Actor, formatTime(params.DecidedAt))
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		dec = SnapshotDecision{
			ID: id, SnapshotID: params.SnapshotID,
			DecisionType: params.DecisionType, Outcome: params.Outcome,
			Reasoning: params.Reasoning, Actor: params.Actor,
			DecidedAt: params.DecidedAt,
		}
		return nil
	})
	return dec, err
}

func (store *Store) ListSnapshotDecisions(ctx context.Context, snapshotID int64) ([]SnapshotDecision, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT id, snapshot_id, decision_type, outcome, reasoning, actor, decided_at
		FROM snapshot_decisions
		WHERE snapshot_id = ?
		ORDER BY decided_at ASC
	`, snapshotID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var decs []SnapshotDecision
	for rows.Next() {
		dec, err := scanSnapshotDecision(rows)
		if err != nil {
			return nil, err
		}
		decs = append(decs, dec)
	}
	return decs, rows.Err()
}

func scanSnapshotAnnotation(scanner snapshotScanner) (SnapshotAnnotation, error) {
	var ann SnapshotAnnotation
	var createdAt string
	if err := scanner.Scan(
		&ann.ID,
		&ann.SnapshotID,
		&ann.AnnotationType,
		&ann.Content,
		&ann.Actor,
		&createdAt,
	); err != nil {
		return SnapshotAnnotation{}, err
	}
	var err error
	ann.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return SnapshotAnnotation{}, err
	}
	return ann, nil
}

func (store *Store) CreateSnapshotAnnotation(ctx context.Context, params CreateSnapshotAnnotationParams) (SnapshotAnnotation, error) {
	now := store.now()
	var ann SnapshotAnnotation
	err := store.withTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			INSERT INTO snapshot_annotations (snapshot_id, annotation_type, content, actor, created_at)
			VALUES (?, ?, ?, ?, ?)
		`, params.SnapshotID, params.AnnotationType, params.Content, params.Actor, formatTime(now))
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		ann = SnapshotAnnotation{
			ID: id, SnapshotID: params.SnapshotID,
			AnnotationType: params.AnnotationType, Content: params.Content,
			Actor: params.Actor, CreatedAt: now,
		}
		return nil
	})
	return ann, err
}

func (store *Store) ListSnapshotAnnotations(ctx context.Context, snapshotID int64) ([]SnapshotAnnotation, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT id, snapshot_id, annotation_type, content, actor, created_at
		FROM snapshot_annotations
		WHERE snapshot_id = ?
		ORDER BY created_at ASC
	`, snapshotID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var anns []SnapshotAnnotation
	for rows.Next() {
		ann, err := scanSnapshotAnnotation(rows)
		if err != nil {
			return nil, err
		}
		anns = append(anns, ann)
	}
	return anns, rows.Err()
}

func (store *Store) UpdateSnapshotSearch(ctx context.Context, snapshotID int64, content string) error {
	_, err := store.db.ExecContext(ctx, `
		INSERT INTO snapshot_search (content, snapshot_id)
		VALUES (?, ?)
	`, content, snapshotID)
	return err
}

func (store *Store) SearchSnapshots(ctx context.Context, query string, limit int) ([]Snapshot, error) {
	if limit <= 0 {
		limit = 10
	}

	// Try FTS5 first
	var ids []int64
	rows, err := store.db.QueryContext(ctx, `
		SELECT snapshot_id FROM snapshot_search WHERE content MATCH ? LIMIT ?
	`, query, limit)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err == nil {
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			return store.getSnapshotsByIDs(ctx, ids)
		}
		// FTS returned no results; fall through to LIKE fallback
	}

	// LIKE fallback on summary
	likeQuery := "%" + query + "%"
	rows2, err := store.db.QueryContext(ctx, `
		SELECT id, snapshot_key, workspace_id, initiative_id, scope, scope_key,
			object_type, object_id, object_key, kind, triggered_by,
			status, summary, captured_at, created_at
		FROM snapshots
		WHERE summary LIKE ?
		ORDER BY captured_at DESC
		LIMIT ?
	`, likeQuery, limit)
	if err != nil {
		return nil, err
	}
	defer rows2.Close()
	return scanSnapshots(rows2)
}

func (store *Store) RecordSnapshotCreatedEvent(ctx context.Context, snapshot Snapshot) error {
	payload := runtimeevents.SnapshotCreatedPayload{
		SnapshotKey: snapshot.SnapshotKey,
		ObjectType:  snapshot.ObjectType,
		ObjectID:    snapshot.ObjectID,
		Kind:        snapshot.Kind,
	}
	return appendEventTx(ctx, store.db, eventInsert{
		StreamType: runtimeevents.StreamSnapshot,
		StreamID:   snapshot.ID,
		EventType:  runtimeevents.EventSnapshotCreated,
		Scope:      snapshot.Scope,
		Payload:    payload,
		OccurredAt: time.Now().UTC(),
	})
}

func (store *Store) getSnapshotsByIDs(ctx context.Context, ids []int64) ([]Snapshot, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	query := fmt.Sprintf(`
		SELECT id, snapshot_key, workspace_id, initiative_id, scope, scope_key,
			object_type, object_id, object_key, kind, triggered_by,
			status, summary, captured_at, created_at
		FROM snapshots
		WHERE id IN (%s)
		ORDER BY captured_at DESC
	`, strings.Join(placeholders, ","))
	rows, err := store.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSnapshots(rows)
}
