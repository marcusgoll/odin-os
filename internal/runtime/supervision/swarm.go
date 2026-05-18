package supervision

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"

	"odin-os/internal/core/workitems"
	runtimejobs "odin-os/internal/runtime/jobs"
	"odin-os/internal/store/sqlite"
)

const (
	TriggerParallelResearch = "parallel_research"
	TriggerBuildPlusReview  = "build_plus_review"
	TriggerMultiArtifact    = "multi_artifact"
	TriggerMonitorTriage    = "monitor_triage"
)

var (
	ErrSwarmTriggerNotAdmitted           = errors.New("no valid swarm trigger")
	ErrSwarmRecursiveDelegation          = errors.New("task is already a child delegation")
	ErrSwarmParentCompanionRequired      = errors.New("swarm parent must be companion-owned")
	ErrInvalidDelegationPlan             = errors.New("invalid delegation plan")
	ErrOrchestrationPlanApprovalRequired = errors.New("orchestration plan approval_required")
)

type PlanSwarmParams struct {
	ParentTaskID    int64
	ParentRunID     *int64
	Trigger         string
	ConvergenceMode string
	RequestedBudget int
	RetryBudget     int
	DelegationPlans []DelegationPlan
}

type DelegationPlan struct {
	DelegationKey         string
	Role                  string
	ActionClass           string
	ActionKey             string
	MutationMode          string
	ArtifactTarget        string
	Objective             string
	AcceptanceCriteria    []string
	RequestedTools        []string
	RequestedMemoryScopes []string
	PreferredExecutor     string
	Wave                  int
	WriteScopes           []string
}

type SwarmPlan struct {
	ParentTask  sqlite.Task
	ParentRunID *int64
	Trigger     string
	MaxChildren int
	Delegations []sqlite.Delegation
}

type MaterializedSwarm struct {
	Plan        SwarmPlan
	Delegations []sqlite.Delegation
	Tasks       []sqlite.Task
}

type OrchestrationPlanMaterializationParams struct {
	ParentTaskID int64
	ParentRunID  *int64
	Artifact     runtimejobs.OrchestrationPlanArtifact
}

type MaterializedOrchestrationPlan struct {
	SwarmPlan            SwarmPlan
	ChildDelegationCount int
	ConvergenceMode      string
	BlockedReason        string
}

type planningPolicy struct {
	Swarm struct {
		MaxChildren int `json:"max_children"`
	} `json:"swarm"`
}

func (service Service) PlanSwarm(ctx context.Context, params PlanSwarmParams) (SwarmPlan, error) {
	parentTask, parentRunID, maxChildren, _, createParams, err := service.prepareDelegationBatch(ctx, params)
	if err != nil {
		return SwarmPlan{}, err
	}

	delegations, err := service.Store.CreateDelegations(ctx, createParams)
	if err != nil {
		return SwarmPlan{}, err
	}

	plan := SwarmPlan{
		ParentTask:  parentTask,
		ParentRunID: parentRunID,
		Trigger:     params.Trigger,
		MaxChildren: maxChildren,
		Delegations: delegations,
	}

	materialized, err := service.MaterializeSwarm(ctx, plan)
	if err != nil {
		return SwarmPlan{}, err
	}
	return materialized.Plan, nil
}

func (service Service) prepareDelegationBatch(ctx context.Context, params PlanSwarmParams) (sqlite.Task, *int64, int, []DelegationPlan, []sqlite.CreateDelegationParams, error) {
	if service.Store == nil {
		return sqlite.Task{}, nil, 0, nil, nil, fmt.Errorf("supervision store is required")
	}
	if params.ParentTaskID <= 0 {
		return sqlite.Task{}, nil, 0, nil, nil, fmt.Errorf("parent task is required")
	}

	parentTask, err := service.Store.GetTask(ctx, params.ParentTaskID)
	if err != nil {
		return sqlite.Task{}, nil, 0, nil, nil, err
	}
	if err := service.ensureNotDelegatedChild(ctx, parentTask.ID); err != nil {
		return sqlite.Task{}, nil, 0, nil, nil, err
	}
	if !isSupportedConvergenceMode(params.ConvergenceMode) {
		return sqlite.Task{}, nil, 0, nil, nil, fmt.Errorf("unsupported convergence mode %q", params.ConvergenceMode)
	}

	parentRunID, err := service.resolveParentRunID(ctx, parentTask, params.ParentRunID)
	if err != nil {
		return sqlite.Task{}, nil, 0, nil, nil, err
	}

	companion, err := service.parentCompanion(ctx, parentTask.CompanionID)
	if err != nil {
		return sqlite.Task{}, nil, 0, nil, nil, err
	}

	maxChildren, err := resolveMaxChildren(companion.PlanningPolicyJSON, params.RequestedBudget, len(params.DelegationPlans))
	if err != nil {
		return sqlite.Task{}, nil, 0, nil, nil, err
	}
	selectedPlans := boundedDelegationPlans(params.DelegationPlans, maxChildren)
	if err := validateDelegationPlans(selectedPlans); err != nil {
		return sqlite.Task{}, nil, 0, nil, nil, err
	}
	if err := validateSwarmTrigger(params.Trigger, selectedPlans); err != nil {
		return sqlite.Task{}, nil, 0, nil, nil, err
	}

	jobService := service.Jobs
	if jobService.Store == nil {
		jobService.Store = service.Store
	}

	createParams := make([]sqlite.CreateDelegationParams, 0, len(selectedPlans))
	for _, plan := range selectedPlans {
		admission, err := jobService.NarrowDelegationAdmission(runtimejobs.DelegationAdmissionInput{
			ParentTask:            parentTask,
			ParentRunID:           parentRunID,
			Companion:             companion,
			RequestedTools:        plan.RequestedTools,
			RequestedMemoryScopes: plan.RequestedMemoryScopes,
			PreferredExecutor:     plan.PreferredExecutor,
		})
		if err != nil {
			return sqlite.Task{}, nil, 0, nil, nil, err
		}

		detailsJSON, err := marshalDelegationDetails(parentTask, parentRunID, params, maxChildren, plan, admission)
		if err != nil {
			return sqlite.Task{}, nil, 0, nil, nil, err
		}

		createParams = append(createParams, sqlite.CreateDelegationParams{
			ParentTaskID:    parentTask.ID,
			ParentRunID:     parentRunID,
			ProjectID:       parentTask.ProjectID,
			Scope:           parentTask.Scope,
			DelegationKey:   strings.TrimSpace(plan.DelegationKey),
			Role:            strings.TrimSpace(plan.Role),
			ActionClass:     strings.TrimSpace(plan.ActionClass),
			ActionKey:       strings.TrimSpace(plan.ActionKey),
			MutationMode:    strings.TrimSpace(plan.MutationMode),
			Status:          "queued",
			ConvergenceMode: params.ConvergenceMode,
			ArtifactTarget:  strings.TrimSpace(plan.ArtifactTarget),
			Executor:        admission.Executor,
			DetailsJSON:     detailsJSON,
		})
	}
	return parentTask, parentRunID, maxChildren, selectedPlans, createParams, nil
}

func (service Service) MaterializeOrchestrationPlan(ctx context.Context, params OrchestrationPlanMaterializationParams) (MaterializedOrchestrationPlan, error) {
	if service.Store == nil {
		return MaterializedOrchestrationPlan{}, fmt.Errorf("supervision store is required")
	}
	if params.ParentTaskID <= 0 {
		return MaterializedOrchestrationPlan{}, fmt.Errorf("parent task is required")
	}
	if !strings.EqualFold(strings.TrimSpace(params.Artifact.ApprovalState), "approved") {
		return MaterializedOrchestrationPlan{
			ConvergenceMode: orchestrationConvergenceMode(params.Artifact),
			BlockedReason:   "approval_required",
		}, ErrOrchestrationPlanApprovalRequired
	}
	if err := validateOrchestrationPlanForMaterialization(params.Artifact); err != nil {
		return MaterializedOrchestrationPlan{
			ConvergenceMode: orchestrationConvergenceMode(params.Artifact),
			BlockedReason:   "invalid_plan",
		}, err
	}

	delegationPlans := orchestrationDelegationPlans(params.Artifact)
	convergenceMode := orchestrationConvergenceMode(params.Artifact)
	parentTask, parentRunID, maxChildren, _, createParams, err := service.prepareDelegationBatch(ctx, PlanSwarmParams{
		ParentTaskID:    params.ParentTaskID,
		ParentRunID:     params.ParentRunID,
		Trigger:         TriggerBuildPlusReview,
		ConvergenceMode: convergenceMode,
		RequestedBudget: len(delegationPlans),
		DelegationPlans: delegationPlans,
	})
	if err != nil {
		return MaterializedOrchestrationPlan{
			ConvergenceMode: convergenceMode,
			BlockedReason:   orchestrationBlockedReason(err),
		}, err
	}
	delegations, _, err := service.Store.MaterializeDelegationBatch(ctx, sqlite.MaterializeDelegationBatchParams{
		ParentTaskID: parentTask.ID,
		Delegations:  createParams,
	})
	if err != nil {
		return MaterializedOrchestrationPlan{
			ConvergenceMode: convergenceMode,
			BlockedReason:   orchestrationBlockedReason(err),
		}, err
	}
	materialized, err := service.MaterializeSwarm(ctx, SwarmPlan{
		ParentTask:  parentTask,
		ParentRunID: parentRunID,
		Trigger:     TriggerBuildPlusReview,
		MaxChildren: maxChildren,
		Delegations: delegations,
	})
	if err != nil {
		return MaterializedOrchestrationPlan{
			ConvergenceMode: convergenceMode,
			BlockedReason:   orchestrationBlockedReason(err),
		}, err
	}
	return MaterializedOrchestrationPlan{
		SwarmPlan:            materialized.Plan,
		ChildDelegationCount: len(materialized.Delegations),
		ConvergenceMode:      convergenceMode,
		BlockedReason:        "",
	}, nil
}

func (service Service) MaterializeSwarm(ctx context.Context, plan SwarmPlan) (MaterializedSwarm, error) {
	if service.Store == nil {
		return MaterializedSwarm{}, fmt.Errorf("supervision store is required")
	}
	if plan.ParentTask.ID <= 0 {
		return MaterializedSwarm{}, fmt.Errorf("swarm parent task is required")
	}

	workItemService := workitems.Service{Store: service.Store}
	result := MaterializedSwarm{
		Plan:        plan,
		Delegations: make([]sqlite.Delegation, 0, len(plan.Delegations)),
		Tasks:       make([]sqlite.Task, 0, len(plan.Delegations)),
	}

	for _, delegation := range plan.Delegations {
		task, updatedDelegation, err := service.materializeDelegationTask(ctx, workItemService, plan.ParentTask, delegation)
		if err != nil {
			return MaterializedSwarm{}, err
		}
		result.Tasks = append(result.Tasks, task)
		result.Delegations = append(result.Delegations, updatedDelegation)
	}
	result.Plan.Delegations = append([]sqlite.Delegation(nil), result.Delegations...)
	return result, nil
}

func (service Service) ensureNotDelegatedChild(ctx context.Context, taskID int64) error {
	delegations, err := service.Store.ListDelegations(ctx, sqlite.ListDelegationsParams{
		ChildTaskID: &taskID,
	})
	if err != nil {
		return err
	}
	if len(delegations) > 0 {
		return ErrSwarmRecursiveDelegation
	}
	return nil
}

func (service Service) resolveParentRunID(ctx context.Context, parentTask sqlite.Task, requested *int64) (*int64, error) {
	if requested == nil {
		return nil, nil
	}
	run, err := service.Store.GetRun(ctx, *requested)
	if err != nil {
		return nil, err
	}
	if run.TaskID != parentTask.ID {
		return nil, fmt.Errorf("run %d does not belong to task %d", run.ID, parentTask.ID)
	}
	return requested, nil
}

func (service Service) parentCompanion(ctx context.Context, companionID *int64) (sqlite.Companion, error) {
	if companionID == nil {
		return sqlite.Companion{}, ErrSwarmParentCompanionRequired
	}
	return service.Store.GetCompanionByID(ctx, *companionID)
}

func resolveMaxChildren(rawPlanningPolicy string, requestedBudget int, availablePlans int) (int, error) {
	if requestedBudget <= 0 {
		return 0, fmt.Errorf("%w: requested child budget is required", ErrInvalidDelegationPlan)
	}
	policy := planningPolicy{}
	trimmed := strings.TrimSpace(rawPlanningPolicy)
	if trimmed != "" && trimmed != "{}" {
		if err := json.Unmarshal([]byte(trimmed), &policy); err != nil {
			return 0, fmt.Errorf("invalid companion planning policy JSON: %w", err)
		}
	}

	maxChildren := requestedBudget
	if policy.Swarm.MaxChildren > 0 && (maxChildren <= 0 || policy.Swarm.MaxChildren < maxChildren) {
		maxChildren = policy.Swarm.MaxChildren
	}
	if maxChildren <= 0 {
		return 0, fmt.Errorf("swarm child budget is required")
	}
	if availablePlans > 0 && maxChildren > availablePlans {
		maxChildren = availablePlans
	}
	return maxChildren, nil
}

func boundedDelegationPlans(plans []DelegationPlan, maxChildren int) []DelegationPlan {
	if len(plans) <= maxChildren {
		return append([]DelegationPlan(nil), plans...)
	}
	return append([]DelegationPlan(nil), plans[:maxChildren]...)
}

func validateSwarmTrigger(trigger string, plans []DelegationPlan) error {
	trigger = strings.TrimSpace(trigger)
	if len(plans) < 2 {
		return ErrSwarmTriggerNotAdmitted
	}

	switch trigger {
	case TriggerParallelResearch:
		return nil
	case TriggerBuildPlusReview:
		for _, plan := range plans {
			role := strings.ToLower(strings.TrimSpace(plan.Role))
			actionKey := strings.ToLower(strings.TrimSpace(plan.ActionKey))
			if strings.Contains(role, "review") || strings.Contains(actionKey, "review") {
				return nil
			}
		}
		return ErrSwarmTriggerNotAdmitted
	case TriggerMultiArtifact:
		seen := make(map[string]struct{}, len(plans))
		for _, plan := range plans {
			target := strings.TrimSpace(plan.ArtifactTarget)
			if target == "" {
				continue
			}
			seen[target] = struct{}{}
		}
		if len(seen) < 2 {
			return ErrSwarmTriggerNotAdmitted
		}
		return nil
	case TriggerMonitorTriage:
		seenRoles := make(map[string]struct{}, len(plans))
		for _, plan := range plans {
			role := strings.TrimSpace(plan.Role)
			if role == "" {
				continue
			}
			seenRoles[role] = struct{}{}
		}
		if len(seenRoles) < 2 {
			return ErrSwarmTriggerNotAdmitted
		}
		return nil
	default:
		return ErrSwarmTriggerNotAdmitted
	}
}

func isSupportedConvergenceMode(mode string) bool {
	switch strings.TrimSpace(mode) {
	case "merge", "review_gate", "rank", "quorum":
		return true
	default:
		return false
	}
}

func validateDelegationPlans(plans []DelegationPlan) error {
	for _, plan := range plans {
		if strings.TrimSpace(plan.DelegationKey) == "" {
			return fmt.Errorf("%w: delegation_key is required", ErrInvalidDelegationPlan)
		}
		if strings.TrimSpace(plan.Role) == "" {
			return fmt.Errorf("%w: role is required", ErrInvalidDelegationPlan)
		}
		if strings.TrimSpace(plan.ActionClass) == "" {
			return fmt.Errorf("%w: action_class is required", ErrInvalidDelegationPlan)
		}
		if strings.TrimSpace(plan.ActionKey) == "" {
			return fmt.Errorf("%w: action_key is required", ErrInvalidDelegationPlan)
		}
		if strings.TrimSpace(plan.MutationMode) == "" {
			return fmt.Errorf("%w: mutation_mode is required", ErrInvalidDelegationPlan)
		}
		if strings.TrimSpace(plan.ArtifactTarget) == "" {
			return fmt.Errorf("%w: artifact_target is required", ErrInvalidDelegationPlan)
		}
		if strings.TrimSpace(plan.Objective) == "" {
			return fmt.Errorf("%w: objective is required", ErrInvalidDelegationPlan)
		}
	}
	return nil
}

func (service Service) materializeDelegationTask(ctx context.Context, workItemService workitems.Service, parentTask sqlite.Task, delegation sqlite.Delegation) (sqlite.Task, sqlite.Delegation, error) {
	currentDelegation, err := service.Store.GetDelegation(ctx, delegation.ID)
	if err != nil {
		return sqlite.Task{}, sqlite.Delegation{}, err
	}
	delegation = currentDelegation
	if delegation.ChildTaskID != nil {
		task, err := service.Store.GetTask(ctx, *delegation.ChildTaskID)
		if err != nil {
			return sqlite.Task{}, sqlite.Delegation{}, err
		}
		return task, delegation, nil
	}

	task, err := workItemService.QueueDelegatedChild(ctx, workitems.QueueDelegatedChildParams{
		ParentTask: parentTask,
		Delegation: delegation,
		Objective:  delegationObjective(delegation.DetailsJSON),
	})
	if err != nil {
		task, delegation, reuseErr := service.reuseConcurrentDelegationChildTask(ctx, parentTask, delegation, err)
		if reuseErr != nil {
			return sqlite.Task{}, sqlite.Delegation{}, reuseErr
		}
		return task, delegation, nil
	}

	updatedDelegation, err := service.Store.AttachDelegationChildTask(ctx, sqlite.AttachDelegationChildTaskParams{
		DelegationID: delegation.ID,
		ChildTaskID:  task.ID,
	})
	if err != nil {
		return sqlite.Task{}, sqlite.Delegation{}, err
	}
	return task, updatedDelegation, nil
}

func (service Service) reuseConcurrentDelegationChildTask(ctx context.Context, parentTask sqlite.Task, delegation sqlite.Delegation, createErr error) (sqlite.Task, sqlite.Delegation, error) {
	if !strings.Contains(createErr.Error(), "UNIQUE constraint failed: tasks.project_id, tasks.key") {
		return sqlite.Task{}, sqlite.Delegation{}, createErr
	}
	taskKey := materializedDelegationChildTaskKey(parentTask, delegation)
	task, err := service.Store.GetTaskByProjectAndKey(ctx, parentTask.ProjectID, taskKey)
	if err != nil {
		return sqlite.Task{}, sqlite.Delegation{}, createErr
	}
	updatedDelegation, err := service.Store.AttachDelegationChildTask(ctx, sqlite.AttachDelegationChildTaskParams{
		DelegationID: delegation.ID,
		ChildTaskID:  task.ID,
	})
	if err != nil {
		return sqlite.Task{}, sqlite.Delegation{}, err
	}
	return task, updatedDelegation, nil
}

func materializedDelegationChildTaskKey(parentTask sqlite.Task, delegation sqlite.Delegation) string {
	parentKey := strings.TrimSpace(parentTask.Key)
	if parentKey == "" {
		parentKey = fmt.Sprintf("task-%d", parentTask.ID)
	}
	delegationKey := strings.TrimSpace(delegation.DelegationKey)
	if delegationKey == "" {
		delegationKey = fmt.Sprintf("delegation-%d", delegation.ID)
	}
	if delegation.ID > 0 {
		return fmt.Sprintf("%s-%s-%d", parentKey, delegationKey, delegation.ID)
	}
	return parentKey + "-" + delegationKey
}

func marshalDelegationDetails(parentTask sqlite.Task, parentRunID *int64, params PlanSwarmParams, maxChildren int, plan DelegationPlan, admission runtimejobs.DelegationAdmissionProfile) (string, error) {
	type parentRef struct {
		TaskID       int64  `json:"task_id"`
		RunID        *int64 `json:"run_id,omitempty"`
		WorkspaceID  *int64 `json:"workspace_id,omitempty"`
		InitiativeID *int64 `json:"initiative_id,omitempty"`
		CompanionID  *int64 `json:"companion_id,omitempty"`
	}
	payload := map[string]any{
		"objective":           strings.TrimSpace(plan.Objective),
		"acceptance_criteria": uniqueNonEmptyStrings(plan.AcceptanceCriteria),
		"wave":                plan.Wave,
		"write_scopes":        uniqueNonEmptyStrings(plan.WriteScopes),
		"swarm": map[string]any{
			"trigger":          strings.TrimSpace(params.Trigger),
			"max_children":     maxChildren,
			"requested_budget": params.RequestedBudget,
			"retry_budget":     params.RetryBudget,
			"convergence_mode": strings.TrimSpace(params.ConvergenceMode),
		},
		"admission": map[string]any{
			"executor":      admission.Executor,
			"allowed_tools": admission.AllowedTools,
			"memory_view": map[string]any{
				"mode":   admission.MemoryView.Mode,
				"scopes": admission.MemoryView.Scopes,
			},
		},
		"parent": parentRef{
			TaskID:       parentTask.ID,
			RunID:        parentRunID,
			WorkspaceID:  parentTask.WorkspaceID,
			InitiativeID: parentTask.InitiativeID,
			CompanionID:  parentTask.CompanionID,
		},
	}
	return marshalJSON(payload)
}

func validateOrchestrationPlanForMaterialization(artifact runtimejobs.OrchestrationPlanArtifact) error {
	var problems []string
	if strings.TrimSpace(artifact.Objective) == "" {
		problems = append(problems, "objective is required")
	}
	if len(artifact.ChildSlices) == 0 {
		problems = append(problems, "child slices are required")
	}
	if len(artifact.VerificationCommands) == 0 {
		problems = append(problems, "verification command is required")
	}
	if strings.TrimSpace(artifact.Reviewer.Role) == "" || len(artifact.Reviewer.Criteria) == 0 {
		problems = append(problems, "reviewer with criteria is required")
	}
	for i, child := range artifact.ChildSlices {
		label := orchestrationChildLabel(child, i)
		if strings.TrimSpace(child.Objective) == "" {
			problems = append(problems, fmt.Sprintf("%s objective is required", label))
		}
		if child.Wave <= 0 {
			problems = append(problems, fmt.Sprintf("%s wave must be positive", label))
		}
		if len(child.WriteScopes) == 0 {
			problems = append(problems, fmt.Sprintf("%s write scope is required", label))
		}
		if child.Budget.MaxAttempts <= 0 && child.Budget.MaxRuntimeMinutes <= 0 {
			problems = append(problems, fmt.Sprintf("%s child budget is required", label))
		}
	}
	problems = append(problems, validateOrchestrationSameWaveWriteScopes(artifact.ChildSlices)...)
	if len(problems) > 0 {
		return fmt.Errorf("invalid orchestration plan: %s", strings.Join(problems, "; "))
	}
	return nil
}

func validateOrchestrationSameWaveWriteScopes(slices []runtimejobs.OrchestrationChildSlice) []string {
	var problems []string
	for i := 0; i < len(slices); i++ {
		for j := i + 1; j < len(slices); j++ {
			if slices[i].Wave != slices[j].Wave {
				continue
			}
			for _, left := range slices[i].WriteScopes {
				for _, right := range slices[j].WriteScopes {
					if orchestrationWriteScopesOverlap(left, right) {
						problems = append(problems, fmt.Sprintf("same-wave write scope overlap between %s and %s: %s overlaps %s", orchestrationChildLabel(slices[i], i), orchestrationChildLabel(slices[j], j), left, right))
					}
				}
			}
		}
	}
	return problems
}

func orchestrationDelegationPlans(artifact runtimejobs.OrchestrationPlanArtifact) []DelegationPlan {
	plans := make([]DelegationPlan, 0, len(artifact.ChildSlices)+1)
	for _, child := range artifact.ChildSlices {
		artifactTarget := strings.TrimSpace(child.ArtifactTarget)
		if artifactTarget == "" {
			artifactTarget = strings.Join(uniqueNonEmptyStrings(child.WriteScopes), ",")
		}
		delegationKey := strings.TrimSpace(child.ID)
		if delegationKey == "" {
			delegationKey = orchestrationDelegationKey(child)
		}
		plans = append(plans, DelegationPlan{
			DelegationKey:      delegationKey,
			Role:               defaultString(child.Role, "executor"),
			ActionClass:        defaultString(child.ActionClass, "mutation"),
			ActionKey:          defaultString(child.ActionKey, "implement"),
			MutationMode:       defaultString(child.MutationMode, "isolated_worktree"),
			ArtifactTarget:     artifactTarget,
			Objective:          strings.TrimSpace(child.Objective),
			AcceptanceCriteria: append([]string(nil), artifact.AcceptanceCriteria...),
			RequestedTools:     []string{"repo_read", "branch_proposal"},
			PreferredExecutor:  child.Executor,
			Wave:               child.Wave,
			WriteScopes:        append([]string(nil), child.WriteScopes...),
		})
	}
	reviewerWave := maxOrchestrationWave(artifact.ChildSlices) + 1
	plans = append(plans, DelegationPlan{
		DelegationKey:      "review",
		Role:               strings.TrimSpace(artifact.Reviewer.Role),
		ActionClass:        "analysis",
		ActionKey:          "review",
		MutationMode:       "read_only",
		ArtifactTarget:     "review",
		Objective:          "Review orchestration results for " + strings.TrimSpace(artifact.Objective),
		AcceptanceCriteria: append([]string(nil), artifact.Reviewer.Criteria...),
		RequestedTools:     []string{"repo_read"},
		Wave:               reviewerWave,
		WriteScopes:        nil,
	})
	return plans
}

func orchestrationConvergenceMode(artifact runtimejobs.OrchestrationPlanArtifact) string {
	if len(artifact.ChildSlices) > 0 && strings.TrimSpace(artifact.Reviewer.Role) != "" {
		return "review_gate"
	}
	return "merge"
}

func orchestrationBlockedReason(err error) string {
	switch {
	case errors.Is(err, ErrOrchestrationPlanApprovalRequired):
		return "approval_required"
	case errors.Is(err, ErrSwarmRecursiveDelegation):
		return "recursive_delegation_denied"
	case errors.Is(err, sqlite.ErrDelegationMaterializationConflict):
		return "materialization_conflict"
	case err != nil:
		return "materialization_failed"
	default:
		return ""
	}
}

func orchestrationChildLabel(child runtimejobs.OrchestrationChildSlice, index int) string {
	if strings.TrimSpace(child.ID) != "" {
		return strings.TrimSpace(child.ID)
	}
	return fmt.Sprintf("child slice %d", index+1)
}

func orchestrationDelegationKey(child runtimejobs.OrchestrationChildSlice) string {
	source := strings.TrimSpace(child.Title)
	if source == "" {
		source = strings.TrimSpace(child.Objective)
	}
	var builder strings.Builder
	lastDash := false
	for _, character := range strings.ToLower(source) {
		switch {
		case character >= 'a' && character <= 'z':
			builder.WriteRune(character)
			lastDash = false
		case character >= '0' && character <= '9':
			builder.WriteRune(character)
			lastDash = false
		default:
			if !lastDash && builder.Len() > 0 {
				builder.WriteByte('-')
				lastDash = true
			}
		}
	}
	key := strings.Trim(builder.String(), "-")
	if key == "" {
		return "child"
	}
	return key
}

func orchestrationWriteScopesOverlap(left string, right string) bool {
	left = cleanOrchestrationWriteScope(left)
	right = cleanOrchestrationWriteScope(right)
	if left == "" || right == "" {
		return false
	}
	if left == right {
		return true
	}
	return strings.HasPrefix(left, right+"/") || strings.HasPrefix(right, left+"/")
}

func cleanOrchestrationWriteScope(value string) string {
	value = strings.TrimSpace(value)
	value = strings.TrimPrefix(value, "./")
	value = path.Clean(value)
	if value == "." {
		return ""
	}
	return value
}

func maxOrchestrationWave(slices []runtimejobs.OrchestrationChildSlice) int {
	maxWave := 0
	for _, child := range slices {
		if child.Wave > maxWave {
			maxWave = child.Wave
		}
	}
	return maxWave
}

func defaultString(value string, fallback string) string {
	if strings.TrimSpace(value) != "" {
		return strings.TrimSpace(value)
	}
	return fallback
}

func marshalJSON(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

func uniqueNonEmptyStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(values))
	filtered := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		filtered = append(filtered, value)
	}
	return filtered
}

func delegationObjective(detailsJSON string) string {
	type payload struct {
		Objective string `json:"objective"`
	}

	var decoded payload
	if err := json.Unmarshal([]byte(detailsJSON), &decoded); err != nil {
		return ""
	}
	return strings.TrimSpace(decoded.Objective)
}

func (service Service) AggregateDelegationArtifacts(ctx context.Context, delegationID int64) (AggregationResult, error) {
	if service.Store == nil {
		return AggregationResult{}, fmt.Errorf("supervision store is required")
	}
	if delegationID <= 0 {
		return AggregationResult{}, fmt.Errorf("delegation is required")
	}

	delegation, err := service.Store.GetDelegation(ctx, delegationID)
	if err != nil {
		return AggregationResult{}, err
	}
	artifacts, err := service.Store.ListDelegationArtifacts(ctx, sqlite.ListDelegationArtifactsParams{
		DelegationID: delegation.ID,
		ArtifactType: "result",
	})
	if err != nil {
		return AggregationResult{}, err
	}
	return AggregateConvergence(delegation.ConvergenceMode, artifacts)
}
