package teams

import (
	"context"
	"fmt"
	"strings"
	"time"

	"odin-os/internal/cli/scope"
	"odin-os/internal/executors/contract"
	executorrouter "odin-os/internal/executors/router"
	"odin-os/internal/registry"
	jobsvc "odin-os/internal/runtime/jobs"
	"odin-os/internal/store/sqlite"
)

const (
	maxTeamTurns    = 10
	consensusMarker = "CONSENSUS"
)

type Service struct {
	Store            *sqlite.Store
	Jobs             jobsvc.Service
	RegistrySnapshot registry.Snapshot
	Executors        map[string]contract.Executor
	ExecutorConfig   executorrouter.Config
	ModelRegistry    executorrouter.ModelRegistry
}

func (service Service) RunTeam(ctx context.Context, input TeamInput) (sqlite.Task, error) {
	if service.Store == nil {
		return sqlite.Task{}, fmt.Errorf("teams service requires store")
	}

	agentItem, ok := service.RegistrySnapshot.ByKey[input.AgentKey]
	if !ok {
		return sqlite.Task{}, fmt.Errorf("agent %q not found in registry", input.AgentKey)
	}
	if !agentItem.Team.Enabled {
		return sqlite.Task{}, fmt.Errorf("agent %q does not have an enabled team profile", input.AgentKey)
	}
	if len(agentItem.Team.Members) < 2 {
		return sqlite.Task{}, fmt.Errorf("team must have at least 2 members, found %d", len(agentItem.Team.Members))
	}

	project, err := service.resolveProject(ctx, input.ResolvedScope)
	if err != nil {
		return sqlite.Task{}, err
	}

	task, err := service.Store.CreateTask(ctx, sqlite.CreateTaskParams{
		ProjectID:       project.ID,
		Key:             fmt.Sprintf("team-%d", time.Now().Unix()),
		Title:           input.Intent,
		Status:          "running",
		Scope:           string(input.ResolvedScope.Kind),
		RequestedBy:     input.RequestedBy,
		ExecutionIntent: input.Intent,
	})
	if err != nil {
		return sqlite.Task{}, fmt.Errorf("create team task: %w", err)
	}

	policy := agentItem.Team.ConvergencePolicy
	if policy == "" {
		policy = "consensus_required"
	}
	if _, err := service.Store.CreateTeamTask(ctx, sqlite.CreateTeamTaskParams{
		TaskID:            task.ID,
		ConvergencePolicy: policy,
	}); err != nil {
		return sqlite.Task{}, fmt.Errorf("create team task config: %w", err)
	}

	go service.runTurnLoop(context.Background(), task, agentItem.Team.Members, input)

	return task, nil
}

func (service Service) runTurnLoop(ctx context.Context, task sqlite.Task, members []registry.TeamMemberProfile, input TeamInput) {
	turnCount := 0
	memberIndex := 0

	for turnCount < maxTeamTurns {
		member := members[memberIndex]
		turnCount++

		prompt, err := service.buildPrompt(ctx, task, member, members)
		if err != nil {
			_ = service.transitionTask(ctx, task.ID, "failed", fmt.Sprintf("prompt build failed: %v", err))
			return
		}

		outcome, err := service.Jobs.ExecuteTaskWithRequest(ctx, task.ID, jobsvc.ExecutionRequest{
			PromptOverride: prompt,
			Metadata: map[string]string{
				"team_role":   member.Role,
				"team_turn":   fmt.Sprintf("%d", turnCount),
				"team_member": member.Executor,
			},
		})
		if err != nil {
			_ = service.transitionTask(ctx, task.ID, "failed", fmt.Sprintf("turn %d execution failed: %v", turnCount, err))
			return
		}

		var output string
		if outcome.Run != nil {
			output = outcome.Run.Summary
		}
		if output == "" {
			output = "(no output)"
		}

		_, _ = service.Store.CreateTaskMessage(ctx, sqlite.CreateTaskMessageParams{
			TaskID:      task.ID,
			FromRunID:   nil,
			ToRunID:     nil,
			MessageType: "handoff",
			Payload:     fmt.Sprintf(`{"role":"%s","turn":%d,"output":%q}`, member.Role, turnCount, output),
		})

		if strings.Contains(strings.ToUpper(output), consensusMarker) {
			_ = service.transitionTask(ctx, task.ID, "completed", fmt.Sprintf("consensus reached after %d turns", turnCount))
			return
		}

		memberIndex = (memberIndex + 1) % len(members)
	}

	_ = service.transitionTask(ctx, task.ID, "completed", fmt.Sprintf("max turns (%d) reached", maxTeamTurns))
}

func (service Service) buildPrompt(ctx context.Context, task sqlite.Task, member registry.TeamMemberProfile, members []registry.TeamMemberProfile) (string, error) {
	messages, err := service.Store.ListTaskMessages(ctx, sqlite.ListTaskMessagesParams{TaskID: task.ID})
	if err != nil {
		return "", err
	}

	var history strings.Builder
	if len(messages) > 0 {
		history.WriteString("\n## Team Message History\n")
		for _, msg := range messages {
			history.WriteString(fmt.Sprintf("- %s\n", msg.Payload))
		}
	}

	var peerList strings.Builder
	for _, m := range members {
		if m.Role != member.Role {
			peerList.WriteString(fmt.Sprintf("- %s (%s)\n", m.Role, m.Executor))
		}
	}

	prompt := fmt.Sprintf(`You are %s using executor %s.
Goal: %s
Peers:%s%s
When you finish, include "%s" if you believe the team should finalize.
`,
		member.Role,
		member.Executor,
		task.Title,
		peerList.String(),
		history.String(),
		consensusMarker,
	)
	return prompt, nil
}

func (service Service) transitionTask(ctx context.Context, taskID int64, status string, summary string) error {
	if _, err := service.Store.UpdateTaskStatus(ctx, sqlite.UpdateTaskStatusParams{
		TaskID:  taskID,
		Status:  status,
		Summary: summary,
	}); err != nil {
		return err
	}
	return nil
}

func (service Service) resolveProject(ctx context.Context, resolvedScope scope.Resolution) (sqlite.Project, error) {
	if resolvedScope.ProjectKey != "" {
		p, err := service.Store.GetProjectByKey(ctx, resolvedScope.ProjectKey)
		if err == nil {
			return p, nil
		}
	}
	return sqlite.Project{}, fmt.Errorf("no project found for scope")
}
