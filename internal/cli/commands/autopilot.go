package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"odin-os/internal/runtime/autopilot"
	"odin-os/internal/runtime/jobs"
	"odin-os/internal/runtime/supervision"
	"odin-os/internal/store/sqlite"
)

const AutopilotUsage = "usage: odin autopilot start --project <key> --objective <text> [--json] | odin autopilot status --goal <key> [--json] | odin autopilot pause --goal <key> | odin autopilot resume --goal <key>"

type AutopilotCommand struct {
	Action    string
	Project   string
	Objective string
	Goal      string
	JSON      bool
}

type AutopilotGoalView struct {
	ID             int64     `json:"id"`
	Key            string    `json:"key"`
	Status         string    `json:"status"`
	Objective      string    `json:"objective"`
	ProjectKey     string    `json:"project_key"`
	Strategy       string    `json:"strategy,omitempty"`
	Slices         []string  `json:"slices,omitempty"`
	ReplanCount    int       `json:"replan_count"`
	MaxReplan      int       `json:"max_replan"`
	SecurityStatus string    `json:"security_status,omitempty"`
	ChildWorkItems []string  `json:"child_work_items,omitempty"`
	TerminalReason string    `json:"terminal_reason,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type AutopilotStartView struct {
	Goal AutopilotGoalView `json:"goal"`
}

type AutopilotStatusView struct {
	Goal AutopilotGoalView `json:"goal"`
}

func ParseAutopilot(args []string) (AutopilotCommand, error) {
	if len(args) == 0 {
		return AutopilotCommand{}, fmt.Errorf(AutopilotUsage)
	}
	if args[0] == "help" || args[0] == "--help" {
		return AutopilotCommand{Action: "help"}, nil
	}
	command := AutopilotCommand{Action: strings.ToLower(args[0])}
	switch command.Action {
	case "start", "status", "pause", "resume":
	default:
		return AutopilotCommand{}, fmt.Errorf("unsupported autopilot subcommand: %s", args[0])
	}

	for index := 1; index < len(args); index++ {
		switch args[index] {
		case "--project":
			value, nextIndex, err := requiredValue(args, index, "--project")
			if err != nil {
				return AutopilotCommand{}, err
			}
			command.Project = strings.TrimSpace(value)
			index = nextIndex
		case "--objective":
			value, nextIndex, err := requiredValue(args, index, "--objective")
			if err != nil {
				return AutopilotCommand{}, err
			}
			command.Objective = strings.TrimSpace(value)
			index = nextIndex
		case "--goal":
			value, nextIndex, err := requiredValue(args, index, "--goal")
			if err != nil {
				return AutopilotCommand{}, err
			}
			command.Goal = strings.TrimSpace(value)
			index = nextIndex
		case "--json":
			if command.JSON {
				return AutopilotCommand{}, fmt.Errorf("duplicate --json flag")
			}
			command.JSON = true
		default:
			return AutopilotCommand{}, fmt.Errorf("unknown autopilot argument: %s", args[index])
		}
	}

	switch command.Action {
	case "start":
		if command.Project == "" {
			return AutopilotCommand{}, fmt.Errorf("--project is required")
		}
		if command.Objective == "" {
			return AutopilotCommand{}, fmt.Errorf("--objective is required")
		}
	case "status", "pause", "resume":
		if command.Goal == "" {
			return AutopilotCommand{}, fmt.Errorf("--goal is required")
		}
	}

	return command, nil
}

func RunAutopilot(ctx context.Context, store *sqlite.Store, args []string, stdout io.Writer) error {
	command, err := ParseAutopilot(args)
	if err != nil {
		return err
	}
	if command.Action == "help" {
		_, err := fmt.Fprintln(stdout, AutopilotUsage)
		return err
	}

	switch command.Action {
	case "start":
		return runAutopilotStart(ctx, store, command, stdout)
	case "status":
		return runAutopilotStatus(ctx, store, command, stdout)
	case "pause":
		return runAutopilotPause(ctx, store, command, stdout)
	case "resume":
		return runAutopilotResume(ctx, store, command, stdout)
	}
	return fmt.Errorf("unknown autopilot action: %s", command.Action)
}

func runAutopilotStart(ctx context.Context, store *sqlite.Store, command AutopilotCommand, stdout io.Writer) error {
	project, err := store.GetProjectByKey(ctx, command.Project)
	if err != nil {
		return fmt.Errorf("project %q not found: %w", command.Project, err)
	}

	artifact := autopilot.AutonomousGoalArtifact{
		Type:       "autonomous_goal",
		Version:    1,
		Objective:  command.Objective,
		ProjectKey: command.Project,
		MaxReplan:  3,
	}
	artifactJSON, err := json.Marshal(artifact)
	if err != nil {
		return fmt.Errorf("marshal artifact: %w", err)
	}

	key := fmt.Sprintf("autopilot-%d", time.Now().UnixNano())
	task, err := store.CreateTask(ctx, sqlite.CreateTaskParams{
		ProjectID:     project.ID,
		Key:           key,
		Title:         command.Objective,
		Status:        string(autopilot.GoalQueued),
		WorkKind:      "autonomous_goal",
		ArtifactsJSON: string(artifactJSON),
	})
	if err != nil {
		return fmt.Errorf("create autonomous goal: %w", err)
	}

	view := newAutopilotGoalView(task)
	if command.JSON {
		return WriteJSON(stdout, AutopilotStartView{Goal: view})
	}
	_, err = fmt.Fprintf(stdout, "goal=%s status=%s objective=%q project=%s\n", task.Key, task.Status, task.Title, command.Project)
	return err
}

func runAutopilotStatus(ctx context.Context, store *sqlite.Store, command AutopilotCommand, stdout io.Writer) error {
	task, err := findAutopilotGoalByKey(ctx, store, command.Goal)
	if err != nil {
		return err
	}

	view := newAutopilotGoalView(task)
	if command.JSON {
		return WriteJSON(stdout, AutopilotStatusView{Goal: view})
	}
	_, err = fmt.Fprintf(stdout, "goal=%s status=%s objective=%q strategy=%s replan_count=%d/%d\n",
		view.Key, view.Status, view.Objective, view.Strategy, view.ReplanCount, view.MaxReplan)
	return err
}

func runAutopilotPause(ctx context.Context, store *sqlite.Store, command AutopilotCommand, stdout io.Writer) error {
	if _, err := findAutopilotGoalByKey(ctx, store, command.Goal); err != nil {
		return err
	}
	svc := autopilot.NewService(store, jobs.Service{}, supervision.Service{})
	svc.Pause()
	_, err := fmt.Fprintf(stdout, "autopilot paused goal=%s\n", command.Goal)
	return err
}

func runAutopilotResume(ctx context.Context, store *sqlite.Store, command AutopilotCommand, stdout io.Writer) error {
	if _, err := findAutopilotGoalByKey(ctx, store, command.Goal); err != nil {
		return err
	}
	svc := autopilot.NewService(store, jobs.Service{}, supervision.Service{})
	svc.Resume()
	_, err := fmt.Fprintf(stdout, "autopilot resumed goal=%s\n", command.Goal)
	return err
}

func findAutopilotGoalByKey(ctx context.Context, store *sqlite.Store, key string) (sqlite.Task, error) {
	statuses := []string{
		string(autopilot.GoalQueued),
		string(autopilot.GoalPlanning),
		string(autopilot.GoalPlanReview),
		string(autopilot.GoalRunning),
		string(autopilot.GoalMonitoring),
		string(autopilot.GoalReplanning),
		string(autopilot.GoalCompleted),
		string(autopilot.GoalFailed),
		string(autopilot.GoalAborted),
	}
	for _, status := range statuses {
		tasks, err := store.ListTasksByWorkKindAndStatus(ctx, "autonomous_goal", status)
		if err != nil {
			return sqlite.Task{}, err
		}
		for _, task := range tasks {
			if task.Key == key {
				return task, nil
			}
		}
	}
	return sqlite.Task{}, fmt.Errorf("autopilot goal %q not found", key)
}

func newAutopilotGoalView(task sqlite.Task) AutopilotGoalView {
	view := AutopilotGoalView{
		ID:        task.ID,
		Key:       task.Key,
		Status:    task.Status,
		CreatedAt: task.CreatedAt,
		UpdatedAt: task.UpdatedAt,
	}
	var artifact autopilot.AutonomousGoalArtifact
	if err := json.Unmarshal([]byte(task.ArtifactsJSON), &artifact); err == nil {
		view.Objective = artifact.Objective
		view.ProjectKey = artifact.ProjectKey
		view.Strategy = artifact.Plan.Strategy
		view.Slices = artifact.Plan.Slices
		view.ReplanCount = artifact.ReplanCount
		view.MaxReplan = artifact.MaxReplan
		view.SecurityStatus = artifact.SecurityReview.Status
		view.ChildWorkItems = artifact.ChildWorkItems
		view.TerminalReason = artifact.TerminalReason
	}
	return view
}
