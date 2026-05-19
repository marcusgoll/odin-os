package teams

import (
	"odin-os/internal/cli/scope"
)

type TeamInput struct {
	ResolvedScope scope.Resolution
	AgentKey      string
	RequestedBy   string
	CompanionID   int64
	Intent        string
	Inputs        map[string]string
}

type TeamResult struct {
	Task     interface{}
	PeerRuns []interface{}
	Reason   string
}

type PostMessageInput struct {
	TaskID      int64
	FromRunID   *int64
	ToRunID     *int64
	MessageType string
	Payload     string
}
