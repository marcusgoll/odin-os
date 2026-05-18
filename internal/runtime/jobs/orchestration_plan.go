package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"

	"odin-os/internal/cli/scope"
	"odin-os/internal/store/sqlite"
)

const OrchestrationPlanWorkKind = "orchestration_plan"
const OrchestrationPlanArtifactType = "orchestration_plan"

type CreateOrchestrationPlanParams struct {
	Resolved              scope.Resolution
	Objective             string
	ProjectKey            string
	AcceptanceCriteria    []string
	ChildSlices           []OrchestrationChildSlice
	VerificationCommands  []string
	Reviewer              OrchestrationReviewer
	ApprovalState         string
	RequestedBy           string
	Key                   string
	ExecutionIntent       string
	ExecutionIntentSource string
}

type OrchestrationPlan struct {
	Task      sqlite.Task
	Artifact  OrchestrationPlanArtifact
	Artifacts []OrchestrationPlanArtifact
}

type OrchestrationPlanArtifact struct {
	Type                 string                    `json:"type"`
	Version              int                       `json:"version"`
	Objective            string                    `json:"objective"`
	ProjectKey           string                    `json:"project_key"`
	AcceptanceCriteria   []string                  `json:"acceptance_criteria"`
	ChildSlices          []OrchestrationChildSlice `json:"child_slices"`
	VerificationCommands []string                  `json:"verification_commands"`
	Reviewer             OrchestrationReviewer     `json:"reviewer"`
	ApprovalState        string                    `json:"approval_state"`
	CreatedAt            string                    `json:"created_at"`
}

type OrchestrationChildSlice struct {
	ID             string                   `json:"id"`
	Title          string                   `json:"title"`
	Objective      string                   `json:"objective"`
	WriteScopes    []string                 `json:"write_scopes"`
	Wave           int                      `json:"wave"`
	Role           string                   `json:"role,omitempty"`
	ActionClass    string                   `json:"action_class,omitempty"`
	ActionKey      string                   `json:"action_key,omitempty"`
	MutationMode   string                   `json:"mutation_mode,omitempty"`
	ArtifactTarget string                   `json:"artifact_target,omitempty"`
	Executor       string                   `json:"executor,omitempty"`
	Budget         OrchestrationChildBudget `json:"budget"`
	ExpectedOutput string                   `json:"expected_output"`
	StopCondition  string                   `json:"stop_condition,omitempty"`
}

type OrchestrationChildBudget struct {
	MaxAttempts       int `json:"max_attempts,omitempty"`
	MaxRuntimeMinutes int `json:"max_runtime_minutes,omitempty"`
}

type OrchestrationReviewer struct {
	Role     string   `json:"role"`
	Criteria []string `json:"criteria"`
}

func (service Service) CreateOrchestrationPlan(ctx context.Context, params CreateOrchestrationPlanParams) (OrchestrationPlan, error) {
	if service.Store == nil {
		return OrchestrationPlan{}, fmt.Errorf("job store is required")
	}
	artifact, err := service.buildOrchestrationPlanArtifact(params, 1)
	if err != nil {
		return OrchestrationPlan{}, err
	}
	artifactsJSON, err := marshalOrchestrationPlanArtifacts([]OrchestrationPlanArtifact{artifact})
	if err != nil {
		return OrchestrationPlan{}, err
	}
	title := strings.TrimSpace(params.Objective)
	if title == "" {
		title = "Orchestration plan"
	}
	result, err := service.CreateTaskOnce(ctx, CreateTaskParams{
		Resolved:              params.Resolved,
		Title:                 title,
		AcceptanceCriteria:    artifact.AcceptanceCriteria,
		RequestedBy:           params.RequestedBy,
		Key:                   params.Key,
		WorkKind:              OrchestrationPlanWorkKind,
		ArtifactsJSON:         artifactsJSON,
		ExecutionIntent:       params.ExecutionIntent,
		ExecutionIntentSource: params.ExecutionIntentSource,
	})
	if err != nil {
		return OrchestrationPlan{}, err
	}
	if !result.Created {
		return service.LoadOrchestrationPlan(ctx, result.Task.ID)
	}
	return OrchestrationPlan{Task: result.Task, Artifact: artifact, Artifacts: []OrchestrationPlanArtifact{artifact}}, nil
}

func (service Service) UpdateOrchestrationPlan(ctx context.Context, taskID int64, params CreateOrchestrationPlanParams) (OrchestrationPlan, error) {
	if service.Store == nil {
		return OrchestrationPlan{}, fmt.Errorf("job store is required")
	}
	current, err := service.LoadOrchestrationPlan(ctx, taskID)
	if err != nil {
		return OrchestrationPlan{}, err
	}
	nextVersion := current.Artifact.Version + 1
	artifact, err := service.buildOrchestrationPlanArtifact(params, nextVersion)
	if err != nil {
		return OrchestrationPlan{}, err
	}
	rawArtifacts, err := decodeArtifactEnvelope(current.Task.ArtifactsJSON)
	if err != nil {
		return OrchestrationPlan{}, err
	}
	artifactsJSON, err := appendOrchestrationPlanArtifact(rawArtifacts, artifact)
	if err != nil {
		return OrchestrationPlan{}, err
	}
	artifacts := append(append([]OrchestrationPlanArtifact(nil), current.Artifacts...), artifact)
	task, err := service.Store.UpdateTaskStatus(ctx, sqlite.UpdateTaskStatusParams{
		TaskID:         current.Task.ID,
		Status:         current.Task.Status,
		Summary:        current.Task.Summary,
		TerminalReason: current.Task.TerminalReason,
		ArtifactsJSON:  artifactsJSON,
	})
	if err != nil {
		return OrchestrationPlan{}, err
	}
	return OrchestrationPlan{Task: task, Artifact: artifact, Artifacts: artifacts}, nil
}

func (service Service) LoadOrchestrationPlan(ctx context.Context, taskID int64) (OrchestrationPlan, error) {
	if service.Store == nil {
		return OrchestrationPlan{}, fmt.Errorf("job store is required")
	}
	task, err := service.Store.GetTask(ctx, taskID)
	if err != nil {
		return OrchestrationPlan{}, err
	}
	if task.WorkKind != OrchestrationPlanWorkKind {
		return OrchestrationPlan{}, fmt.Errorf("task %d work_kind %q is not %q", task.ID, task.WorkKind, OrchestrationPlanWorkKind)
	}
	artifacts, err := decodeOrchestrationPlanArtifacts(task.ArtifactsJSON)
	if err != nil {
		return OrchestrationPlan{}, err
	}
	if len(artifacts) == 0 {
		return OrchestrationPlan{}, sql.ErrNoRows
	}
	return OrchestrationPlan{Task: task, Artifact: artifacts[len(artifacts)-1], Artifacts: artifacts}, nil
}

func (service Service) buildOrchestrationPlanArtifact(params CreateOrchestrationPlanParams, version int) (OrchestrationPlanArtifact, error) {
	artifact := OrchestrationPlanArtifact{
		Type:                 OrchestrationPlanArtifactType,
		Version:              version,
		Objective:            strings.TrimSpace(params.Objective),
		ProjectKey:           strings.TrimSpace(params.ProjectKey),
		AcceptanceCriteria:   normalizeStringList(params.AcceptanceCriteria),
		ChildSlices:          normalizeOrchestrationChildSlices(params.ChildSlices),
		VerificationCommands: normalizeStringList(params.VerificationCommands),
		Reviewer: OrchestrationReviewer{
			Role:     strings.TrimSpace(params.Reviewer.Role),
			Criteria: normalizeStringList(params.Reviewer.Criteria),
		},
		ApprovalState: strings.TrimSpace(params.ApprovalState),
		CreatedAt:     service.orchestrationPlanNow().Format(time.RFC3339),
	}
	if artifact.ProjectKey == "" {
		artifact.ProjectKey = strings.TrimSpace(params.Resolved.ProjectKey)
	}
	if artifact.ApprovalState == "" {
		artifact.ApprovalState = "draft"
	}
	if err := validateOrchestrationPlanArtifact(artifact); err != nil {
		return OrchestrationPlanArtifact{}, err
	}
	return artifact, nil
}

func (service Service) orchestrationPlanNow() time.Time {
	if service.Now != nil {
		return service.Now().UTC()
	}
	return time.Now().UTC()
}

func validateOrchestrationPlanArtifact(artifact OrchestrationPlanArtifact) error {
	var problems []string
	if artifact.Objective == "" {
		problems = append(problems, "objective is required")
	}
	if artifact.ProjectKey == "" {
		problems = append(problems, "project key is required")
	}
	if len(artifact.AcceptanceCriteria) == 0 {
		problems = append(problems, "acceptance criteria are required")
	}
	if len(artifact.ChildSlices) == 0 {
		problems = append(problems, "child slices are required")
	}
	if len(artifact.VerificationCommands) == 0 {
		problems = append(problems, "verification command is required")
	}
	if artifact.Reviewer.Role == "" || len(artifact.Reviewer.Criteria) == 0 {
		problems = append(problems, "reviewer with criteria is required")
	}
	problems = append(problems, validateOrchestrationChildSlices(artifact.ChildSlices)...)
	if len(problems) > 0 {
		return fmt.Errorf("invalid orchestration plan: %s", strings.Join(problems, "; "))
	}
	return nil
}

func validateOrchestrationChildSlices(slices []OrchestrationChildSlice) []string {
	var problems []string
	for i, child := range slices {
		label := child.ID
		if label == "" {
			label = fmt.Sprintf("child slice %d", i+1)
		}
		if child.Title == "" {
			problems = append(problems, fmt.Sprintf("%s title is required", label))
		}
		if child.Objective == "" {
			problems = append(problems, fmt.Sprintf("%s objective is required", label))
		}
		if len(child.WriteScopes) == 0 {
			problems = append(problems, fmt.Sprintf("%s write scope must be a repo-relative path", label))
		}
		for _, writeScope := range child.WriteScopes {
			if !isRepoRelativeWriteScope(writeScope) {
				problems = append(problems, fmt.Sprintf("%s write scope %q must be a repo-relative path", label, writeScope))
			}
		}
		if child.Wave <= 0 {
			problems = append(problems, fmt.Sprintf("%s wave must be positive", label))
		}
		if child.Budget.MaxAttempts <= 0 && child.Budget.MaxRuntimeMinutes <= 0 {
			problems = append(problems, fmt.Sprintf("%s child budget is required", label))
		}
	}
	problems = append(problems, validateSameWaveWriteScopes(slices)...)
	return problems
}

func validateSameWaveWriteScopes(slices []OrchestrationChildSlice) []string {
	var problems []string
	for i := 0; i < len(slices); i++ {
		for j := i + 1; j < len(slices); j++ {
			if slices[i].Wave != slices[j].Wave {
				continue
			}
			for _, left := range slices[i].WriteScopes {
				for _, right := range slices[j].WriteScopes {
					if writeScopesOverlap(left, right) {
						problems = append(problems, fmt.Sprintf("same-wave write scope overlap between %s and %s: %s overlaps %s", childSliceLabel(slices[i], i), childSliceLabel(slices[j], j), left, right))
					}
				}
			}
		}
	}
	return problems
}

func childSliceLabel(child OrchestrationChildSlice, index int) string {
	if child.ID != "" {
		return child.ID
	}
	return fmt.Sprintf("child slice %d", index+1)
}

func writeScopesOverlap(left string, right string) bool {
	left = cleanWriteScope(left)
	right = cleanWriteScope(right)
	if left == "" || right == "" {
		return false
	}
	if left == right {
		return true
	}
	return strings.HasPrefix(left, right+"/") || strings.HasPrefix(right, left+"/")
}

func cleanWriteScope(value string) string {
	value = strings.TrimSpace(value)
	value = strings.TrimPrefix(value, "./")
	value = path.Clean(value)
	if value == "." {
		return ""
	}
	return value
}

func normalizeOrchestrationChildSlices(slices []OrchestrationChildSlice) []OrchestrationChildSlice {
	normalized := make([]OrchestrationChildSlice, 0, len(slices))
	for _, child := range slices {
		child.ID = strings.TrimSpace(child.ID)
		child.Title = strings.TrimSpace(child.Title)
		child.Objective = strings.TrimSpace(child.Objective)
		child.WriteScopes = normalizeWriteScopes(child.WriteScopes)
		child.Role = strings.TrimSpace(child.Role)
		child.ActionClass = strings.TrimSpace(child.ActionClass)
		child.ActionKey = strings.TrimSpace(child.ActionKey)
		child.MutationMode = strings.TrimSpace(child.MutationMode)
		child.ArtifactTarget = strings.TrimSpace(child.ArtifactTarget)
		child.Executor = strings.TrimSpace(child.Executor)
		child.ExpectedOutput = strings.TrimSpace(child.ExpectedOutput)
		child.StopCondition = strings.TrimSpace(child.StopCondition)
		normalized = append(normalized, child)
	}
	return normalized
}

func normalizeStringList(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	normalized := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		normalized = append(normalized, value)
	}
	return normalized
}

func normalizeWriteScopes(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	normalized := make([]string, 0, len(values))
	for _, value := range values {
		if hasParentPathSegment(value) {
			value = strings.TrimSpace(value)
		} else {
			value = cleanWriteScope(value)
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		normalized = append(normalized, value)
	}
	return normalized
}

func isRepoRelativeWriteScope(value string) bool {
	if hasParentPathSegment(value) {
		return false
	}
	value = cleanWriteScope(value)
	if value == "" || path.IsAbs(value) {
		return false
	}
	if value == ".." || strings.HasPrefix(value, "../") {
		return false
	}
	return true
}

func hasParentPathSegment(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" {
		return false
	}
	for _, segment := range strings.FieldsFunc(value, func(r rune) bool {
		return r == '/' || r == '\\'
	}) {
		if segment == ".." {
			return true
		}
	}
	return false
}

func marshalOrchestrationPlanArtifacts(artifacts []OrchestrationPlanArtifact) (string, error) {
	payload, err := json.Marshal(artifacts)
	if err != nil {
		return "", err
	}
	return string(payload), nil
}

func appendOrchestrationPlanArtifact(rawArtifacts []json.RawMessage, artifact OrchestrationPlanArtifact) (string, error) {
	payload, err := json.Marshal(artifact)
	if err != nil {
		return "", err
	}
	next := append(append([]json.RawMessage(nil), rawArtifacts...), json.RawMessage(payload))
	artifactsJSON, err := json.Marshal(next)
	if err != nil {
		return "", err
	}
	return string(artifactsJSON), nil
}

func decodeOrchestrationPlanArtifacts(raw string) ([]OrchestrationPlanArtifact, error) {
	rawArtifacts, err := decodeArtifactEnvelope(raw)
	if err != nil {
		return nil, err
	}
	artifacts := make([]OrchestrationPlanArtifact, 0, len(rawArtifacts))
	for _, rawArtifact := range rawArtifacts {
		artifact, ok, err := decodeOrchestrationPlanArtifact(rawArtifact)
		if err != nil {
			return nil, err
		}
		if ok {
			artifacts = append(artifacts, artifact)
		}
	}
	sort.SliceStable(artifacts, func(i, j int) bool {
		return artifacts[i].Version < artifacts[j].Version
	})
	return artifacts, nil
}

func decodeArtifactEnvelope(raw string) ([]json.RawMessage, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var artifacts []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &artifacts); err != nil {
		return nil, err
	}
	return artifacts, nil
}

func decodeOrchestrationPlanArtifact(raw json.RawMessage) (OrchestrationPlanArtifact, bool, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return OrchestrationPlanArtifact{}, false, nil
	}
	var envelope struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return OrchestrationPlanArtifact{}, false, nil
	}
	if envelope.Type != OrchestrationPlanArtifactType {
		return OrchestrationPlanArtifact{}, false, nil
	}
	var artifact OrchestrationPlanArtifact
	if err := json.Unmarshal(raw, &artifact); err != nil {
		return OrchestrationPlanArtifact{}, false, err
	}
	return artifact, true, nil
}
