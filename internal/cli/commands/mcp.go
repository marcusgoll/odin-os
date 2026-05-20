package commands

import (
	"context"
	"fmt"
	"io"
	"os"

	"odin-os/internal/transports/mcp"
)

type MCPCommand struct {
	Name string
	Args []string
}

func ParseMCP(args []string) (MCPCommand, error) {
	if len(args) == 0 {
		return MCPCommand{}, fmt.Errorf("usage: odin mcp serve")
	}
	return MCPCommand{Name: args[0], Args: args[1:]}, nil
}

func RunMCP(ctx context.Context, apiKey, apiBase string, args []string, stdout io.Writer) error {
	cmd, err := ParseMCP(args)
	if err != nil {
		return err
	}
	switch cmd.Name {
	case "serve":
		srv := mcp.NewStdioServer(apiKey, apiBase)
		return srv.Run(os.Stdin, stdout)
	default:
		return fmt.Errorf("unknown mcp command: %s", cmd.Name)
	}
}
