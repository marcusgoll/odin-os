package commands

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"strings"

	"odin-os/internal/cli/scope"
	"odin-os/internal/core/projects"
	"odin-os/internal/runtime/jobs"
	"odin-os/internal/runtime/supervision"
	"odin-os/internal/store/sqlite"
)

const workOrchestrateUsage = "usage: odin work orchestrate plan --project PROJECT --objective OBJECTIVE [--json]|start --from-plan TASK [--json]|status --task TASK [--json]|review --task TASK [--json]"

type workOrchestratePlanView struct {
	TaskKey         string `json:"task_key"`
	TaskID          int64  `json:"task_id"`
	ProjectKey      string `json:"project_key"`
	Objective       string `json:"objective"`
	PlanVersion     int    `json:"plan_version"`
	ApprovalState   string `json:"approval_state"`
	Blocked         bool   `json:"blocked"`
	AdmissionReason string `json:"admission_reason"`
}

type workOrchestrateStatusView struct {
	TaskKey         string `json:"task_key"`
	TaskID          int64  `json:"task_id"`
	ProjectKey      string `json:"project_key"`
	Objective       string `json:"objective"`
	Status          string `json:"status"`
	PlanVersion     int    `json:"plan_version"`
	ApprovalState   string `json:"approval_state"`
	Blocked         bool   `json:"blocked"`
	AdmissionReason string `json:"admission_reason"`
	ChildRunCount   int    `json:"child_run_count"`
}

type workOrchestrateStartView struct {
	ParentTaskKey        string `json:"parent_task_key"`
	ParentTaskID         int64  `json:"parent_task_id"`
	ChildDelegationCount int    `json:"child_delegation_count"`
	ConvergenceMode      string `json:"convergence_mode"`
	BlockedReason        string `json:"blocked_reason"`
}

func runWorkOrchestrate(ctx context.Context, store *sqlite.Store, projectRegistry projects.Registry, args []string, stdout io.Writer, options ...WorkOptions) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		_, err := fmt.Fprintln(stdout, workOrchestrateUsage)
		return err
	}

	switch args[0] {
	case "plan":
		return runWorkOrchestratePlan(ctx, store, projectRegistry, args[1:], stdout, options...)
	case "status":
		return runWorkOrchestrateStatus(ctx, store, projectRegistry, args[1:], stdout, options...)
	case "start":
		return runWorkOrchestrateStart(ctx, store, projectRegistry, args[1:], stdout, options...)
	case "review":
		return fmt.Errorf("odin work orchestrate review is not implemented yet; reviewer execution is not available")
	default:
		return fmt.Errorf("unknown work orchestrate command: %s\n%s", args[0], workOrchestrateUsage)
	}
}

func runWorkOrchestrateStart(ctx context.Context, store *sqlite.Store, projectRegistry projects.Registry, args []string, stdout io.Writer, options ...WorkOptions) error {
	params, leftovers := parseWorkOrchestrateArgs(args)
	jsonOutput := parseBoolFlag(params, "json")
	if _, ok := params["help"]; ok {
		_, err := fmt.Fprintln(stdout, "usage: odin work orchestrate start --from-plan TASK [--json]")
		return err
	}
	if err := rejectLeftoverOrchestrateArgs(leftovers); err != nil {
		return err
	}
	if err := rejectUnknownOrchestrateArgs(params, "from-plan", "json", "help"); err != nil {
		return err
	}

	taskRef := strings.TrimSpace(params["from-plan"])
	if taskRef == "" {
		return fmt.Errorf("from-plan is required")
	}
	task, err := findWorkTask(ctx, store, taskRef)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("unknown orchestration plan task %q", taskRef)
		}
		return err
	}
	if task.WorkKind != jobs.OrchestrationPlanWorkKind {
		return fmt.Errorf("task %q is not an orchestration plan", taskRef)
	}

	jobService := workJobService(store, projectRegistry, options...)
	plan, err := jobService.LoadOrchestrationPlan(ctx, task.ID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("unknown orchestration plan task %q", taskRef)
		}
		return err
	}
	if !strings.EqualFold(strings.TrimSpace(plan.Artifact.ApprovalState), "approved") {
		return fmt.Errorf("orchestration plan %q blocked: approval_required", taskRef)
	}

	materialized, err := supervision.Service{
		Store: store,
		Jobs:  jobService,
	}.MaterializeOrchestrationPlan(ctx, supervision.OrchestrationPlanMaterializationParams{
		ParentTaskID: plan.Task.ID,
		Artifact:     plan.Artifact,
	})
	if err != nil {
		if materialized.BlockedReason != "" {
			return fmt.Errorf("orchestration plan %q blocked: %s: %w", taskRef, materialized.BlockedReason, err)
		}
		return err
	}

	view := workOrchestrateStartView{
		ParentTaskKey:        plan.Task.Key,
		ParentTaskID:         plan.Task.ID,
		ChildDelegationCount: materialized.ChildDelegationCount,
		ConvergenceMode:      materialized.ConvergenceMode,
		BlockedReason:        materialized.BlockedReason,
	}
	if jsonOutput {
		return WriteJSON(stdout, view)
	}
	_, err = fmt.Fprintf(stdout, "parent_task=%s child_delegation_count=%d convergence_mode=%s blocked_reason=%s\n", view.ParentTaskKey, view.ChildDelegationCount, view.ConvergenceMode, view.BlockedReason)
	return err
}

func runWorkOrchestratePlan(ctx context.Context, store *sqlite.Store, projectRegistry projects.Registry, args []string, stdout io.Writer, options ...WorkOptions) error {
	params, leftovers := parseWorkOrchestrateArgs(args)
	jsonOutput := parseBoolFlag(params, "json")
	if _, ok := params["help"]; ok {
		_, err := fmt.Fprintln(stdout, "usage: odin work orchestrate plan --project PROJECT --objective OBJECTIVE [--json]")
		return err
	}
	if err := rejectLeftoverOrchestrateArgs(leftovers); err != nil {
		return err
	}
	if err := rejectUnknownOrchestrateArgs(params, "project", "objective", "json", "help"); err != nil {
		return err
	}

	projectKey := strings.TrimSpace(params["project"])
	objective := strings.TrimSpace(params["objective"])
	if projectKey == "" {
		return fmt.Errorf("project is required")
	}
	if objective == "" {
		return fmt.Errorf("objective is required")
	}

	jobService := workJobService(store, projectRegistry, options...)
	plan, err := jobService.CreateOrchestrationPlan(ctx, jobs.CreateOrchestrationPlanParams{
		Resolved: scope.Resolution{
			Kind:       scope.ScopeProject,
			ProjectKey: projectKey,
		},
		ProjectKey:            projectKey,
		Objective:             objective,
		AcceptanceCriteria:    defaultOrchestrationAcceptanceCriteria(objective),
		ChildSlices:           defaultOrchestrationChildSlices(objective),
		VerificationCommands:  defaultOrchestrationVerificationCommands(projectKey),
		Reviewer:              defaultOrchestrationReviewer(),
		ApprovalState:         "draft",
		RequestedBy:           "operator",
		Key:                   orchestrationPlanTaskKey(objective),
		ExecutionIntent:       "governance",
		ExecutionIntentSource: "operator:work_orchestrate_plan",
	})
	if err != nil {
		return err
	}

	view := workOrchestratePlanOutput(plan)
	if jsonOutput {
		return WriteJSON(stdout, view)
	}
	_, err = fmt.Fprintf(stdout, "task=%s plan_version=%d approval_state=%s blocked=%t admission_reason=%s\n", view.TaskKey, view.PlanVersion, view.ApprovalState, view.Blocked, view.AdmissionReason)
	return err
}

func runWorkOrchestrateStatus(ctx context.Context, store *sqlite.Store, projectRegistry projects.Registry, args []string, stdout io.Writer, options ...WorkOptions) error {
	params, leftovers := parseWorkOrchestrateArgs(args)
	jsonOutput := parseBoolFlag(params, "json")
	if _, ok := params["help"]; ok {
		_, err := fmt.Fprintln(stdout, "usage: odin work orchestrate status --task TASK [--json]")
		return err
	}
	if err := rejectLeftoverOrchestrateArgs(leftovers); err != nil {
		return err
	}
	if err := rejectUnknownOrchestrateArgs(params, "task", "json", "help"); err != nil {
		return err
	}

	taskRef := strings.TrimSpace(params["task"])
	if taskRef == "" {
		return fmt.Errorf("task is required")
	}
	task, err := findWorkTask(ctx, store, taskRef)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("unknown orchestration plan task %q", taskRef)
		}
		return err
	}
	if task.WorkKind != jobs.OrchestrationPlanWorkKind {
		return fmt.Errorf("task %q is not an orchestration plan", taskRef)
	}

	plan, err := workJobService(store, projectRegistry, options...).LoadOrchestrationPlan(ctx, task.ID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("unknown orchestration plan task %q", taskRef)
		}
		return err
	}

	view := workOrchestrateStatusOutput(plan)
	if jsonOutput {
		return WriteJSON(stdout, view)
	}
	_, err = fmt.Fprintf(stdout, "task=%s status=%s objective=%q plan_version=%d approval_state=%s blocked=%t admission_reason=%s child_run_count=%d\n", view.TaskKey, view.Status, view.Objective, view.PlanVersion, view.ApprovalState, view.Blocked, view.AdmissionReason, view.ChildRunCount)
	return err
}

func workJobService(store *sqlite.Store, projectRegistry projects.Registry, options ...WorkOptions) jobs.Service {
	jobService := jobs.Service{Store: store, Registry: projectRegistry}
	if len(options) > 0 && options[0].JobService.Store != nil {
		jobService = options[0].JobService
	}
	return jobService
}

func workOrchestratePlanOutput(plan jobs.OrchestrationPlan) workOrchestratePlanView {
	blocked, reason := orchestrationPlanAdmission(plan.Artifact.ApprovalState)
	return workOrchestratePlanView{
		TaskKey:         plan.Task.Key,
		TaskID:          plan.Task.ID,
		ProjectKey:      plan.Artifact.ProjectKey,
		Objective:       plan.Artifact.Objective,
		PlanVersion:     plan.Artifact.Version,
		ApprovalState:   plan.Artifact.ApprovalState,
		Blocked:         blocked,
		AdmissionReason: reason,
	}
}

func workOrchestrateStatusOutput(plan jobs.OrchestrationPlan) workOrchestrateStatusView {
	blocked, reason := orchestrationPlanAdmission(plan.Artifact.ApprovalState)
	return workOrchestrateStatusView{
		TaskKey:         plan.Task.Key,
		TaskID:          plan.Task.ID,
		ProjectKey:      plan.Artifact.ProjectKey,
		Objective:       plan.Artifact.Objective,
		Status:          plan.Task.Status,
		PlanVersion:     plan.Artifact.Version,
		ApprovalState:   plan.Artifact.ApprovalState,
		Blocked:         blocked,
		AdmissionReason: reason,
		ChildRunCount:   0,
	}
}

func orchestrationPlanAdmission(approvalState string) (bool, string) {
	switch strings.ToLower(strings.TrimSpace(approvalState)) {
	case "approved":
		return false, ""
	case "":
		return true, "approval_state_missing"
	default:
		return true, "approval_required"
	}
}

func defaultOrchestrationAcceptanceCriteria(objective string) []string {
	return []string{
		"Plan is reviewable through odin work orchestrate status",
		"Child execution remains blocked until the plan is approved",
		"Verification evidence is required before shipping readiness",
	}
}

func defaultOrchestrationChildSlices(objective string) []jobs.OrchestrationChildSlice {
	title := strings.TrimSpace(objective)
	if title == "" {
		title = "orchestration objective"
	}
	return []jobs.OrchestrationChildSlice{{
		ID:             orchestrationPlanTaskKey(title) + "-implementation",
		Title:          "Implement " + title,
		Objective:      title,
		WriteScopes:    []string{"docs/superpowers/plans"},
		Wave:           1,
		Budget:         jobs.OrchestrationChildBudget{MaxAttempts: 1},
		ExpectedOutput: "Implementation evidence and verification summary",
		StopCondition:  "Stop before launching child work until the parent plan is approved",
	}}
}

func defaultOrchestrationVerificationCommands(string) []string {
	return []string{"odin work orchestrate status --task TASK --json"}
}

func defaultOrchestrationReviewer() jobs.OrchestrationReviewer {
	return jobs.OrchestrationReviewer{
		Role: "final-reviewer",
		Criteria: []string{
			"Confirm the plan matches the requested objective",
			"Confirm child execution has not started during planning",
			"Confirm required verification evidence is present before shipping",
		},
	}
}

func orchestrationPlanTaskKey(objective string) string {
	return "orchestration-plan-" + commandSlug(objective)
}

func commandSlug(input string) string {
	input = strings.ToLower(strings.TrimSpace(input))
	var builder strings.Builder
	lastDash := false
	for _, character := range input {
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
	result := strings.Trim(builder.String(), "-")
	if result == "" {
		return "task"
	}
	return result
}

func parseWorkOrchestrateArgs(args []string) (map[string]string, []string) {
	values := make(map[string]string)
	var leftovers []string
	for index := 0; index < len(args); index++ {
		arg := args[index]
		if !strings.HasPrefix(arg, "--") {
			leftovers = append(leftovers, arg)
			continue
		}
		key := strings.TrimPrefix(arg, "--")
		if orchestrateBoolFlag(key) {
			values[key] = "true"
			continue
		}
		if next := index + 1; next < len(args) && !strings.HasPrefix(args[next], "--") {
			values[key] = args[next]
			index = next
			continue
		}
		values[key] = ""
	}
	return values, leftovers
}

func orchestrateBoolFlag(key string) bool {
	switch key {
	case "json", "help":
		return true
	default:
		return false
	}
}

func rejectLeftoverOrchestrateArgs(leftovers []string) error {
	if len(leftovers) == 0 {
		return nil
	}
	return fmt.Errorf("unexpected work orchestrate argument: %s", leftovers[0])
}

func rejectUnknownOrchestrateArgs(params map[string]string, allowed ...string) error {
	allowedSet := make(map[string]struct{}, len(allowed))
	for _, key := range allowed {
		allowedSet[key] = struct{}{}
	}
	for key := range params {
		if _, ok := allowedSet[key]; ok {
			continue
		}
		return fmt.Errorf("unknown work orchestrate argument: %s", key)
	}
	return nil
}
