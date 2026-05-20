package commands

import (
	"fmt"
	"strconv"
	"strings"
)

type TaskCommand struct {
	Name               string
	ProjectKey         string
	TaskKey            string
	Title              string
	AcceptanceCriteria []string
	JSON               bool
	Limit              int
	Offset             int
}

type TaskCreateView struct {
	ID     int64  `json:"id"`
	Key    string `json:"key"`
	Status string `json:"status"`
	Scope  string `json:"scope"`
}

type TaskRunResultView struct {
	ID       int64  `json:"id"`
	Executor string `json:"executor"`
	Status   string `json:"status"`
	Summary  string `json:"summary,omitempty"`
}

type TaskRunView struct {
	Task TaskCreateView     `json:"task"`
	Run  *TaskRunResultView `json:"run,omitempty"`
}

type TaskCommentsView struct {
	TaskKey  string        `json:"task_key"`
	Comments []CommentView `json:"comments"`
}

type TaskBlockersView struct {
	TaskKey  string        `json:"task_key"`
	Blockers []BlockerView `json:"blockers"`
}

func ParseTask(args []string) (TaskCommand, error) {
	if len(args) == 0 {
		return TaskCommand{}, fmt.Errorf("usage: odin task <create|run|comments|blockers> --project <key> [--title <title>] [--acceptance <criterion>] [--json] [--limit <n>] [--offset <n>]")
	}

	command := TaskCommand{Name: strings.ToLower(args[0])}
	switch command.Name {
	case "create", "run", "comments", "blockers":
	default:
		return TaskCommand{}, fmt.Errorf("unsupported task subcommand: %s", args[0])
	}

	for index := 1; index < len(args); index++ {
		switch args[index] {
		case "--project":
			if index+1 >= len(args) {
				return TaskCommand{}, fmt.Errorf("--project requires a value")
			}
			index++
			command.ProjectKey = strings.TrimSpace(args[index])
		case "--title":
			if index+1 >= len(args) {
				return TaskCommand{}, fmt.Errorf("--title requires a value")
			}
			index++
			command.Title = strings.TrimSpace(args[index])
		case "--acceptance", "--acceptance-criteria":
			if index+1 >= len(args) {
				return TaskCommand{}, fmt.Errorf("%s requires a value", args[index])
			}
			index++
			criterion := strings.TrimSpace(args[index])
			if criterion != "" {
				command.AcceptanceCriteria = append(command.AcceptanceCriteria, criterion)
			}
		case "--json":
			if command.JSON {
				return TaskCommand{}, fmt.Errorf("duplicate --json flag")
			}
			command.JSON = true
		case "--task":
			if index+1 >= len(args) {
				return TaskCommand{}, fmt.Errorf("--task requires a value")
			}
			index++
			command.TaskKey = strings.TrimSpace(args[index])
		case "--limit":
			if index+1 >= len(args) {
				return TaskCommand{}, fmt.Errorf("--limit requires a value")
			}
			index++
			val, err := strconv.Atoi(strings.TrimSpace(args[index]))
			if err != nil || val < 0 {
				return TaskCommand{}, fmt.Errorf("--limit must be a non-negative integer")
			}
			command.Limit = val
		case "--offset":
			if index+1 >= len(args) {
				return TaskCommand{}, fmt.Errorf("--offset requires a value")
			}
			index++
			val, err := strconv.Atoi(strings.TrimSpace(args[index]))
			if err != nil || val < 0 {
				return TaskCommand{}, fmt.Errorf("--offset must be a non-negative integer")
			}
			command.Offset = val
		default:
			return TaskCommand{}, fmt.Errorf("unknown task argument: %s", args[index])
		}
	}

	if command.ProjectKey == "" {
		return TaskCommand{}, fmt.Errorf("--project is required")
	}

	switch command.Name {
	case "create", "run":
		if command.Title == "" {
			return TaskCommand{}, fmt.Errorf("--title is required")
		}
	case "comments", "blockers":
		if command.TaskKey == "" {
			return TaskCommand{}, fmt.Errorf("--task is required")
		}
	}

	return command, nil
}
