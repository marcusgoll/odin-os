package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"

	coreintake "odin-os/internal/core/intake"
	"odin-os/internal/core/workspaces"
	"odin-os/internal/store/sqlite"
)

const rawN8NIntakePayloadPolicy = "stored_in_source_facts_json"

type n8nIntakeWebhookPayload struct {
	SchemaVersion    int             `json:"schema_version"`
	Source           string          `json:"source"`
	Type             string          `json:"type"`
	EventKind        string          `json:"event_kind"`
	ProjectKey       string          `json:"project_key"`
	Title            string          `json:"title"`
	Subject          string          `json:"subject"`
	Summary          string          `json:"summary"`
	Body             string          `json:"body"`
	ExternalObjectID string          `json:"external_object_id"`
	ActionKey        string          `json:"action_key"`
	DedupKey         string          `json:"dedup_key"`
	RequestedBy      string          `json:"requested_by"`
	Actor            string          `json:"actor"`
	SourceURI        string          `json:"source_uri"`
	ObservedAt       string          `json:"observed_at"`
	WorkflowID       string          `json:"workflow_id"`
	WorkflowName     string          `json:"workflow_name"`
	ExecutionID      string          `json:"execution_id"`
	Payload          json.RawMessage `json:"payload"`
}

type n8nIntakeWebhookResponse struct {
	DeliveryMode string                   `json:"delivery_mode"`
	Accepted     bool                     `json:"accepted"`
	Source       string                   `json:"source"`
	EventKind    string                   `json:"event_kind"`
	IntakeItem   n8nIntakeWebhookItemView `json:"intake_item"`
}

type n8nIntakeWebhookItemView struct {
	ID         int64  `json:"id"`
	Key        string `json:"key"`
	Status     string `json:"status"`
	Source     string `json:"source"`
	IntakeType string `json:"intake_type"`
	DedupeKey  string `json:"dedupe_key"`
	ProjectKey string `json:"project_key,omitempty"`
	Subject    string `json:"subject"`
}

func handleN8NIntakeWebhook(writer http.ResponseWriter, request *http.Request, deps Dependencies, now func() time.Time) {
	if deps.Store == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "n8n_intake_unavailable", "runtime store unavailable")
		return
	}
	if statusCode, ok := authorizeWebhookToken(request, deps.N8NWebhookToken, "X-Odin-N8N-Token"); !ok {
		writeN8NAuthorizationError(writer, statusCode)
		return
	}

	var payload n8nIntakeWebhookPayload
	body, err := io.ReadAll(http.MaxBytesReader(writer, request.Body, 1<<20))
	if err != nil {
		writeAPIError(writer, http.StatusBadRequest, "invalid_n8n_body", err.Error())
		return
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		writeAPIError(writer, http.StatusBadRequest, "invalid_n8n_payload", err.Error())
		return
	}
	item, err := createN8NIntakeItem(request.Context(), deps, payload, now)
	if err != nil {
		writeAPIError(writer, http.StatusBadRequest, "n8n_intake_create_failed", err.Error())
		return
	}
	writeJSON(writer, http.StatusAccepted, n8nIntakeWebhookResponse{
		DeliveryMode: "n8n_webhook",
		Accepted:     true,
		Source:       item.SourceFamily,
		EventKind:    item.EventKind,
		IntakeItem: n8nIntakeWebhookItemView{
			ID:         item.ID,
			Key:        fmt.Sprintf("intake-%d", item.ID),
			Status:     item.Status,
			Source:     item.SourceFamily,
			IntakeType: item.EventKind,
			DedupeKey:  item.DedupeKey,
			ProjectKey: item.ScopeKey,
			Subject:    item.Subject,
		},
	})
}

func createN8NIntakeItem(ctx context.Context, deps Dependencies, payload n8nIntakeWebhookPayload, now func() time.Time) (sqlite.IntakeItem, error) {
	if payload.SchemaVersion != 0 && payload.SchemaVersion != 1 {
		return sqlite.IntakeItem{}, fmt.Errorf("schema_version must be 1")
	}
	source := strings.TrimSpace(payload.Source)
	if source == "" {
		source = "n8n"
	}
	if !strings.EqualFold(source, "n8n") {
		return sqlite.IntakeItem{}, fmt.Errorf("source must be n8n")
	}
	eventKind := firstNonEmpty(payload.EventKind, payload.Type)
	if eventKind == "" {
		return sqlite.IntakeItem{}, fmt.Errorf("event_kind or type is required")
	}
	if err := validateWebhookMachineValue("event_kind", eventKind); err != nil {
		return sqlite.IntakeItem{}, err
	}
	subject := firstNonEmpty(payload.Subject, payload.Title)
	if subject == "" {
		return sqlite.IntakeItem{}, fmt.Errorf("title or subject is required")
	}
	actor := firstNonEmpty(payload.Actor, payload.RequestedBy)
	if actor == "" {
		actor = "n8n"
	}
	if err := validateWebhookMachineValue("requested_by", actor); err != nil {
		return sqlite.IntakeItem{}, err
	}
	payloadJSON := payload.Payload
	if len(payloadJSON) == 0 {
		payloadJSON = json.RawMessage(`{}`)
	}
	if !json.Valid(payloadJSON) {
		return sqlite.IntakeItem{}, fmt.Errorf("payload must be valid JSON")
	}
	var payloadObject map[string]any
	if err := json.Unmarshal(payloadJSON, &payloadObject); err != nil {
		return sqlite.IntakeItem{}, fmt.Errorf("payload must be a JSON object")
	}
	if payloadObject == nil {
		return sqlite.IntakeItem{}, fmt.Errorf("payload must be a JSON object")
	}

	scopeKind := ""
	projectKey := strings.TrimSpace(payload.ProjectKey)
	if projectKey != "" {
		if err := validateWebhookMachineValue("project_key", projectKey); err != nil {
			return sqlite.IntakeItem{}, err
		}
		if len(deps.Registry.Projects()) > 0 {
			if _, ok := deps.Registry.Lookup(projectKey); !ok {
				return sqlite.IntakeItem{}, fmt.Errorf("unknown project %q", projectKey)
			}
		}
		scopeKind = "project"
	}

	observedAt, err := parseOptionalWebhookTime(payload.ObservedAt)
	if err != nil {
		return sqlite.IntakeItem{}, err
	}
	externalObjectID := firstNonEmpty(payload.ExternalObjectID, payload.ActionKey, payload.DedupKey, payload.ExecutionID)
	envelope := coreintake.SourceEnvelope{
		SourceFamily:     "n8n",
		ExternalObjectID: externalObjectID,
		EventKind:        eventKind,
		ObservedAt:       observedAt,
		Subject:          subject,
		Body:             strings.TrimSpace(payload.Body),
		Summary:          strings.TrimSpace(payload.Summary),
		Actor:            actor,
		SourceURI:        strings.TrimSpace(payload.SourceURI),
		AdapterFacts: map[string]any{
			"n8n.workflow_id":   strings.TrimSpace(payload.WorkflowID),
			"n8n.workflow_name": strings.TrimSpace(payload.WorkflowName),
			"n8n.execution_id":  strings.TrimSpace(payload.ExecutionID),
		},
	}
	if err := envelope.Validate(); err != nil {
		return sqlite.IntakeItem{}, err
	}
	dedupeKey := envelope.DedupeKey(workspaces.DefaultWorkspaceKey)
	factsJSON, err := n8nSourceFactsJSON(payload, envelope, dedupeKey, payloadObject)
	if err != nil {
		return sqlite.IntakeItem{}, err
	}
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	receivedAt := now().UTC()
	return deps.Store.CreateIntakeItem(ctx, sqlite.CreateIntakeItemParams{
		WorkspaceID:         workspaces.DefaultWorkspaceKey,
		SourceFamily:        "n8n",
		ExternalObjectID:    externalObjectID,
		EventKind:           eventKind,
		Subject:             subject,
		DedupeKey:           dedupeKey,
		DedupeRecipeVersion: coreintake.DedupeRecipeVersion,
		SourceFactsJSON:     factsJSON,
		Status:              "received",
		Scope:               scopeKind,
		ScopeKey:            projectKey,
		Summary:             firstNonEmpty(payload.Summary, subject),
		ReceivedAt:          receivedAt,
	})
}

func n8nSourceFactsJSON(payload n8nIntakeWebhookPayload, envelope coreintake.SourceEnvelope, dedupeKey string, payloadObject map[string]any) (string, error) {
	facts := map[string]any{
		"source":                "n8n",
		"source_family":         envelope.SourceFamily,
		"external_object_id":    envelope.ExternalObjectID,
		"event_kind":            envelope.EventKind,
		"intake_type":           envelope.EventKind,
		"subject":               envelope.Subject,
		"body":                  envelope.Body,
		"summary":               envelope.Summary,
		"requested_by":          envelope.Actor,
		"actor":                 envelope.Actor,
		"source_uri":            envelope.SourceURI,
		"payload_policy":        rawN8NIntakePayloadPolicy,
		"received_via":          "odin_n8n_webhook",
		"dedupe_key":            dedupeKey,
		"dedupe_recipe_version": coreintake.DedupeRecipeVersion,
		"upstream_dedup_key":    strings.TrimSpace(payload.DedupKey),
		"payload":               payloadObject,
		"workflow": map[string]string{
			"id":           strings.TrimSpace(payload.WorkflowID),
			"name":         strings.TrimSpace(payload.WorkflowName),
			"execution_id": strings.TrimSpace(payload.ExecutionID),
		},
	}
	if strings.TrimSpace(payload.ProjectKey) != "" {
		facts["project_key"] = strings.TrimSpace(payload.ProjectKey)
	}
	if !envelope.ObservedAt.IsZero() {
		facts["observed_at"] = envelope.ObservedAt.UTC().Format(time.RFC3339)
	}
	encoded, err := json.Marshal(facts)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

func parseOptionalWebhookTime(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, nil
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("observed_at must be RFC3339")
	}
	return parsed.UTC(), nil
}

func validateWebhookMachineValue(name string, value string) error {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	for _, char := range value {
		if unicode.IsSpace(char) || unicode.IsControl(char) {
			return fmt.Errorf("%s must not contain whitespace or control characters", name)
		}
	}
	return nil
}

func writeN8NAuthorizationError(writer http.ResponseWriter, statusCode int) {
	switch statusCode {
	case http.StatusServiceUnavailable:
		writeAPIError(writer, statusCode, "n8n_webhook_disabled", "n8n webhook intake is disabled")
	case http.StatusUnauthorized:
		writeAPIError(writer, statusCode, "n8n_webhook_auth_required", "n8n webhook authentication is required")
	default:
		writeAPIError(writer, statusCode, "n8n_webhook_auth_failed", "n8n webhook authentication failed")
	}
}

func authorizeWebhookToken(request *http.Request, configuredToken string, headerName string) (int, bool) {
	configuredToken = strings.TrimSpace(configuredToken)
	if configuredToken == "" {
		return http.StatusServiceUnavailable, false
	}
	token := strings.TrimSpace(request.Header.Get(headerName))
	if token == "" {
		const prefix = "Bearer "
		authorization := strings.TrimSpace(request.Header.Get("Authorization"))
		if strings.HasPrefix(authorization, prefix) {
			token = strings.TrimSpace(strings.TrimPrefix(authorization, prefix))
		}
	}
	if token == "" {
		return http.StatusUnauthorized, false
	}
	if subtle.ConstantTimeCompare([]byte(token), []byte(configuredToken)) != 1 {
		return http.StatusForbidden, false
	}
	return http.StatusOK, true
}
