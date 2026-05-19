package snapshots

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"odin-os/internal/store/sqlite"
)

type Service struct {
	Store *sqlite.Store
}

type Recorder struct {
	Store *sqlite.Store
}

type CreateParams struct {
	WorkspaceID  int64
	InitiativeID *int64
	Scope        string
	ScopeKey     string
	ObjectType   string
	ObjectID     int64
	ObjectKey    string
	Kind         string
	TriggeredBy  string
	Summary      string
	StateJSON    string
	Decision     *DecisionInput
	CapturedAt   time.Time
}

type DecisionInput struct {
	DecisionType string
	Outcome      string
	Reasoning    string
	Actor        string
}

type SnapshotView struct {
	Snapshot    sqlite.Snapshot
	State       *sqlite.SnapshotState
	Decisions   []sqlite.SnapshotDecision
	Events      []sqlite.SnapshotEvent
	Annotations []sqlite.SnapshotAnnotation
}

func (r *Recorder) Record(ctx context.Context, params CreateParams) (sqlite.Snapshot, error) {
	if r.Store == nil {
		return sqlite.Snapshot{}, fmt.Errorf("snapshot recorder store is required")
	}

	capturedAt := params.CapturedAt
	if capturedAt.IsZero() {
		capturedAt = time.Now().UTC()
	}

	snapshot, err := r.Store.CreateSnapshot(ctx, sqlite.CreateSnapshotParams{
		WorkspaceID:  params.WorkspaceID,
		InitiativeID: params.InitiativeID,
		Scope:        params.Scope,
		ScopeKey:     params.ScopeKey,
		ObjectType:   params.ObjectType,
		ObjectID:     params.ObjectID,
		ObjectKey:    params.ObjectKey,
		Kind:         params.Kind,
		TriggeredBy:  params.TriggeredBy,
		Summary:      params.Summary,
		CapturedAt:   capturedAt,
	})
	if err != nil {
		return sqlite.Snapshot{}, err
	}

	// Write canonical event
	eventType := "state_captured"
	payload := map[string]any{
		"state_schema_version": "1",
		"source":               params.ObjectType,
	}
	if params.StateJSON != "" {
		payload["state_json"] = params.StateJSON
	}

	if params.Decision != nil {
		eventType = "decision_recorded"
		payload = map[string]any{
			"decision_type": params.Decision.DecisionType,
			"outcome":       params.Decision.Outcome,
			"reasoning":     params.Decision.Reasoning,
		}
	}

	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		return sqlite.Snapshot{}, err
	}

	_, err = r.Store.CreateSnapshotEvent(ctx, sqlite.CreateSnapshotEventParams{
		SnapshotID:  snapshot.ID,
		EventType:   eventType,
		Actor:       params.TriggeredBy,
		PayloadJSON: string(payloadJSON),
		OccurredAt:  capturedAt,
	})
	if err != nil {
		return sqlite.Snapshot{}, err
	}

	// Eagerly materialize state or decision
	if params.StateJSON != "" {
		hash := sha256.Sum256([]byte(params.StateJSON))
		_, err = r.Store.CreateSnapshotState(ctx, sqlite.CreateSnapshotStateParams{
			SnapshotID: snapshot.ID,
			StateJSON:  params.StateJSON,
			StateHash:  hex.EncodeToString(hash[:]),
			CapturedAt: capturedAt,
		})
		if err != nil {
			return sqlite.Snapshot{}, err
		}
	}

	if params.Decision != nil {
		_, err = r.Store.CreateSnapshotDecision(ctx, sqlite.CreateSnapshotDecisionParams{
			SnapshotID:   snapshot.ID,
			DecisionType: params.Decision.DecisionType,
			Outcome:      params.Decision.Outcome,
			Reasoning:    params.Decision.Reasoning,
			Actor:        params.Decision.Actor,
			DecidedAt:    capturedAt,
		})
		if err != nil {
			return sqlite.Snapshot{}, err
		}
	}

	// Update FTS index
	searchContent := strings.Join([]string{
		snapshot.Summary,
		snapshot.ObjectKey,
		params.StateJSON,
	}, " ")
	_ = r.Store.UpdateSnapshotSearch(ctx, snapshot.ID, searchContent)

	// Emit runtime event
	_ = r.Store.RecordSnapshotCreatedEvent(ctx, snapshot)

	return snapshot, nil
}

func (s *Service) Show(ctx context.Context, snapshotKey string) (SnapshotView, error) {
	if s.Store == nil {
		return SnapshotView{}, fmt.Errorf("snapshot service store is required")
	}

	snapshot, err := s.Store.GetSnapshotByKey(ctx, snapshotKey)
	if err != nil {
		return SnapshotView{}, err
	}

	events, err := s.Store.ListSnapshotEvents(ctx, snapshot.ID)
	if err != nil {
		return SnapshotView{}, err
	}

	state, _ := s.Store.GetSnapshotState(ctx, snapshot.ID)
	decisions, _ := s.Store.ListSnapshotDecisions(ctx, snapshot.ID)
	annotations, _ := s.Store.ListSnapshotAnnotations(ctx, snapshot.ID)

	view := SnapshotView{
		Snapshot: snapshot,
		Events:   events,
	}
	if state.ID > 0 {
		view.State = &state
	}
	if len(decisions) > 0 {
		view.Decisions = decisions
	}
	if len(annotations) > 0 {
		view.Annotations = annotations
	}
	return view, nil
}

func (s *Service) List(ctx context.Context, params sqlite.ListSnapshotsParams) ([]sqlite.Snapshot, error) {
	if s.Store == nil {
		return nil, fmt.Errorf("snapshot service store is required")
	}
	return s.Store.ListSnapshots(ctx, params)
}

func (s *Service) Search(ctx context.Context, query string, limit int) ([]sqlite.Snapshot, error) {
	if s.Store == nil {
		return nil, fmt.Errorf("snapshot service store is required")
	}
	if strings.TrimSpace(query) == "" {
		return nil, fmt.Errorf("snapshot search query is required")
	}
	return s.Store.SearchSnapshots(ctx, query, limit)
}

func (s *Service) Feed(ctx context.Context, limit int, cursor string) ([]sqlite.Snapshot, string, error) {
	if s.Store == nil {
		return nil, "", fmt.Errorf("snapshot service store is required")
	}
	if limit <= 0 {
		limit = 20
	}
	listParams := sqlite.ListSnapshotsParams{
		Limit: limit,
	}
	snapshots, err := s.Store.ListSnapshots(ctx, listParams)
	if err != nil {
		return nil, "", err
	}
	nextCursor := ""
	if len(snapshots) > 0 {
		last := snapshots[len(snapshots)-1]
		nextCursor = last.CapturedAt.Format(time.RFC3339)
	}
	return snapshots, nextCursor, nil
}

func (s *Service) Annotate(ctx context.Context, snapshotKey string, annotationType string, content string, actor string) error {
	if s.Store == nil {
		return fmt.Errorf("snapshot service store is required")
	}
	snapshot, err := s.Store.GetSnapshotByKey(ctx, snapshotKey)
	if err != nil {
		return err
	}
	_, err = s.Store.CreateSnapshotAnnotation(ctx, sqlite.CreateSnapshotAnnotationParams{
		SnapshotID:     snapshot.ID,
		AnnotationType: annotationType,
		Content:        content,
		Actor:          actor,
	})
	return err
}

func (s *Service) Archive(ctx context.Context, snapshotKey string) error {
	if s.Store == nil {
		return fmt.Errorf("snapshot service store is required")
	}
	return s.Store.ArchiveSnapshot(ctx, snapshotKey)
}
