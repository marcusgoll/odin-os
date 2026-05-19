// Package autopilot provides autonomous execution for odin-os goals.
package autopilot

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// GoalState represents the status of an autonomous goal.
type GoalState string

const (
	GoalQueued     GoalState = "queued"
	GoalPlanning   GoalState = "planning"
	GoalPlanReview GoalState = "plan_review"
	GoalRunning    GoalState = "running"
	GoalMonitoring GoalState = "monitoring"
	GoalReplanning GoalState = "replanning"
	GoalCompleted  GoalState = "completed"
	GoalFailed     GoalState = "failed"
	GoalAborted    GoalState = "aborted"
)

var validTransitions = map[GoalState]map[GoalState]bool{
	GoalQueued:     {GoalPlanning: true, GoalAborted: true},
	GoalPlanning:   {GoalPlanReview: true, GoalAborted: true},
	GoalPlanReview: {GoalRunning: true, GoalReplanning: true, GoalAborted: true},
	GoalRunning:    {GoalMonitoring: true, GoalAborted: true},
	GoalMonitoring: {GoalCompleted: true, GoalReplanning: true, GoalAborted: true},
	GoalReplanning: {GoalPlanReview: true, GoalFailed: true, GoalAborted: true},
	GoalCompleted:  {GoalAborted: true},
	GoalFailed:     {GoalAborted: true},
	GoalAborted:    {GoalAborted: true},
}

// Transition validates whether a state transition is allowed.
func Transition(from, to GoalState) error {
	if _, ok := validTransitions[from]; !ok {
		return fmt.Errorf("unknown from state %q", from)
	}
	if !validTransitions[from][to] {
		return fmt.Errorf("transition from %q to %q is not allowed", from, to)
	}
	return nil
}

// AutonomousGoalArtifact is stored in tasks.artifacts_json.
type AutonomousGoalArtifact struct {
	Type               string               `json:"type"`
	Version            int                  `json:"version"`
	Objective          string               `json:"objective"`
	ProjectKey         string               `json:"project_key"`
	Plan               GoalPlan             `json:"plan"`
	ReplanCount        int                  `json:"replan_count"`
	MaxReplan          int                  `json:"max_replan"`
	SecurityReview     SecurityReviewResult `json:"security_review"`
	ChildWorkItems     []string             `json:"child_work_items"`
	TerminalReason     string               `json:"terminal_reason"`
	PreviousPlanHashes []string             `json:"previous_plan_hashes"`
}

// GoalPlan describes the execution strategy and slices.
type GoalPlan struct {
	Strategy             string   `json:"strategy"`
	Slices               []string `json:"slices"`
	VerificationCommands []string `json:"verification_commands"`
}

// SecurityReviewResult captures the security companion's decision.
type SecurityReviewResult struct {
	Status               string   `json:"status"`
	Risks                []string `json:"risks"`
	ReviewerDelegationID int64    `json:"reviewer_delegation_id"`
}

var (
	destructiveRe = regexp.MustCompile(`\b(rm|drop|truncate)\b`)
	credentialRe  = regexp.MustCompile(`[A-Z0-9]{20,}`)
)

// PlanHash returns the SHA256 hex digest of the JSON-marshaled plan.
func PlanHash(plan GoalPlan) (string, error) {
	b, err := json.Marshal(plan)
	if err != nil {
		return "", fmt.Errorf("marshal plan: %w", err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// DetectGuardrails evaluates guardrails in order: destructive commands,
// credential exposure, infinite loop (repeated plan hash). It short-circuits
// on the first match and returns (abort=true, reason).
func DetectGuardrails(artifact AutonomousGoalArtifact) (abort bool, reason string) {
	payload, _ := json.Marshal(artifact)
	lower := strings.ToLower(string(payload))

	if destructiveRe.MatchString(lower) {
		return true, "destructive_command_detected"
	}
	if credentialRe.MatchString(string(payload)) {
		return true, "credential_exposure_detected"
	}
	if len(artifact.PreviousPlanHashes) > 0 {
		hash, err := PlanHash(artifact.Plan)
		if err == nil {
			for _, prev := range artifact.PreviousPlanHashes {
				if prev == hash {
					return true, "infinite_loop"
				}
			}
		}
	}
	return false, ""
}
