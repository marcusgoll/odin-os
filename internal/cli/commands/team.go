package commands

import (
	"fmt"
	"strings"
)

const TeamUsage = "usage: odin team run --agent <key> --intent <text> [--json]"

type TeamCommand struct {
	Name     string
	AgentKey string
	Intent   string
	JSON     bool
}

func ParseTeam(args []string) (TeamCommand, error) {
	if len(args) == 0 {
		return TeamCommand{}, fmt.Errorf(TeamUsage)
	}

	command := TeamCommand{Name: strings.ToLower(args[0])}
	switch command.Name {
	case "run":
	default:
		return TeamCommand{}, fmt.Errorf("unsupported team subcommand: %s", args[0])
	}

	for index := 1; index < len(args); index++ {
		switch args[index] {
		case "--agent":
			if index+1 >= len(args) {
				return TeamCommand{}, fmt.Errorf("--agent requires a value")
			}
			index++
			command.AgentKey = strings.TrimSpace(args[index])
		case "--intent":
			if index+1 >= len(args) {
				return TeamCommand{}, fmt.Errorf("--intent requires a value")
			}
			index++
			command.Intent = strings.TrimSpace(args[index])
		case "--json":
			if command.JSON {
				return TeamCommand{}, fmt.Errorf("duplicate --json flag")
			}
			command.JSON = true
		default:
			return TeamCommand{}, fmt.Errorf("unknown team argument: %s", args[index])
		}
	}

	if command.AgentKey == "" {
		return TeamCommand{}, fmt.Errorf("--agent is required")
	}
	if command.Intent == "" {
		return TeamCommand{}, fmt.Errorf("--intent is required")
	}

	return command, nil
}
