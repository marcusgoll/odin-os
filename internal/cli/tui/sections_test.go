package tui

import (
	"strings"
	"testing"

	"odin-os/internal/cli/overview"
)

func TestRenderHeader(t *testing.T) {
	t.Parallel()
	view := overview.View{Workspace: overview.WorkspaceLane{WorkspaceKey: "default"}}
	out := renderHeader(view, 80, 1)
	if !strings.Contains(out, "ODIN") || !strings.Contains(out, "default") {
		t.Fatalf("header = %q", out)
	}
}

func TestRenderAttentionCollapsed(t *testing.T) {
	t.Parallel()
	view := sampleOverview()
	out := renderAttention(view, 80, 1)
	if !strings.Contains(out, "Attention:") {
		t.Fatalf("collapsed attention = %q", out)
	}
}

func TestRenderAttentionExpanded(t *testing.T) {
	t.Parallel()
	view := sampleOverview()
	out := renderAttention(view, 80, 5)
	if !strings.Contains(out, "Attention") {
		t.Fatalf("missing title: %q", out)
	}
	if !strings.Contains(out, "APPROVAL") || !strings.Contains(out, "BLOCKED") {
		t.Fatalf("expanded attention missing badges: %q", out)
	}
}

func TestRenderActiveExecutionCollapsed(t *testing.T) {
	t.Parallel()
	view := sampleOverview()
	out := renderActiveExecution(view, 80, 1)
	if !strings.Contains(out, "Active:") {
		t.Fatalf("collapsed active execution = %q", out)
	}
}

func TestRenderActiveExecutionExpanded(t *testing.T) {
	t.Parallel()
	view := sampleOverview()
	out := renderActiveExecution(view, 80, 5)
	if !strings.Contains(out, "Active Execution") {
		t.Fatalf("missing title: %q", out)
	}
	if !strings.Contains(out, "alpha-task") {
		t.Fatalf("missing work item: %q", out)
	}
}

func sampleOverview() overview.View {
	runID := int64(7)
	owner := "primary"
	project := "alpha"

	return overview.View{
		Readiness: overview.ReadinessLane{
			HealthStatus: "healthy",
		},
		Workspace: overview.WorkspaceLane{
			Wiring:               overview.WiringLive,
			WorkspaceKey:         "default",
			Name:                 "Default Workspace",
			Status:               "active",
			ControlScope:         "global",
			DefaultCompanionKey:  "primary",
			InitiativeCount:      1,
			CompanionCount:       1,
			OpenWorkItemCount:    1,
			ActiveRunCount:       1,
			PendingApprovalCount: 1,
			BlockedWorkItemCount: 1,
		},
		Initiatives: []overview.InitiativeSummary{
			{
				InitiativeKey:        "alpha",
				Title:                "Alpha",
				Kind:                 "managed_project",
				Status:               "active",
				OwnerCompanionKey:    &owner,
				LinkedProjectKey:     &project,
				OpenWorkItemCount:    1,
				ActiveRunCount:       1,
				PendingApprovalCount: 1,
				BlockedWorkItemCount: 1,
			},
		},
		WorkItems: []overview.WorkItemSummary{
			{
				ProjectKey:       "alpha",
				InitiativeKey:    &project,
				CompanionKey:     &owner,
				WorkItemKey:      "alpha-task",
				Title:            "Alpha task",
				Status:           "blocked",
				Scope:            "project",
				CurrentRunID:     &runID,
				CurrentRunStatus: "running",
				RunAttempts: []overview.RunAttemptSummary{
					{
						RunID:        7,
						WorkItemKey:  "alpha-task",
						ProjectKey:   "alpha",
						CompanionKey: &owner,
						Executor:     "codex",
						Status:       "running",
						Attempt:      1,
					},
				},
			},
		},
		Companions: overview.CompanionLane{
			Wiring: overview.WiringLive,
			Items: []overview.CompanionSummary{
				{
					CompanionKey:         "primary",
					Title:                "Primary Assistant",
					Kind:                 "assistant",
					Status:               "active",
					OwnedInitiativeCount: 1,
					OpenWorkItemCount:    1,
					ActiveRunCount:       1,
					PendingApprovalCount: 1,
					BlockedWorkItemCount: 1,
				},
			},
		},
		CapabilityCatalog: overview.CapabilityCatalogLane{
			Wiring:               overview.WiringCatalogBacked,
			AgentDefinitionCount: 1,
			SkillCount:           1,
			WorkflowCount:        1,
			CommandCount:         1,
			ToolCount:            4,
		},
		CapabilityTruth: overview.CapabilityTruthLane{
			Wiring:              overview.WiringLive,
			AuthoredAssetCount:  7,
			RuntimeProvenCount:  1,
			PartialCount:        2,
			AdvisoryCount:       4,
			UnknownCount:        0,
			HighRiskFamilyCount: 1,
			Notes: []string{
				"Registry prompts are authored assets until runtime proof exists.",
			},
			Items: []overview.CapabilityTruthSummary{
				{
					Kind:                "agent",
					Key:                 "finance-advisor",
					Title:               "Finance Advisor",
					TruthLevel:          "authored_asset",
					CountsAsImplemented: false,
					Proof:               []string{"registry/agents"},
				},
				{
					Kind:                "agent",
					Key:                 "portal-delivery-agent",
					Title:               "Portal Delivery Agent",
					TruthLevel:          "runtime_proven",
					CountsAsImplemented: true,
					Proof:               []string{"odin companion delegate", "jobs", "runs", "delegations", "logs"},
				},
			},
		},
		SkillActivity: overview.SkillActivityLane{
			Wiring:                      overview.WiringLive,
			ReviewRequiredArtifactCount: 1,
		},
		ReviewQueue: overview.ReviewQueueLane{
			Wiring:             overview.WiringLive,
			TotalCount:         5,
			IntakeCount:        1,
			ApprovalCount:      1,
			KnowledgeCount:     1,
			SkillArtifactCount: 1,
			FailedWorkCount:    1,
		},
		Approvals: []overview.ApprovalSummary{
			{
				ApprovalID:      1,
				RunID:           &runID,
				ProjectKey:      "alpha",
				CompanionKey:    &owner,
				WorkItemKey:     "alpha-task",
				Status:          "pending",
				RequestedAt:     "2026-04-23T00:00:00Z",
				ResolverSupport: "unsupported",
			},
		},
		Observability: overview.ObservabilityLane{
			Wiring: overview.WiringLive,
			ActiveRuns: []overview.RunAttemptSummary{
				{
					RunID:        7,
					WorkItemKey:  "alpha-task",
					ProjectKey:   "alpha",
					CompanionKey: &owner,
					Executor:     "codex",
					Status:       "running",
					Attempt:      1,
				},
			},
			BlockedWork: []overview.BlockedWorkSummary{
				{
					WorkItemKey:  "alpha-task",
					ProjectKey:   "alpha",
					CompanionKey: &owner,
					Source:       "approval",
					Reason:       "pending",
				},
			},
			RecoveryGuidance: []overview.RetryRecoveryGuidanceSummary{
				{
					TaskID:                 1,
					WorkItemKey:            "alpha-task",
					ProjectKey:             "alpha",
					CompanionKey:           &owner,
					Source:                 "codex",
					Status:                 "failed",
					Decision:               "retry_allowed",
					RetryEligible:          true,
					RetryCount:             1,
					MaxAttempts:            3,
					LastError:              "driver failed proof",
					RecoveryRecommendation: "retry from review queue",
				},
			},
			Incidents: []overview.IncidentSummary{
				{
					IncidentID:   1,
					WorkItemKey:  "alpha-task",
					ProjectKey:   "alpha",
					CompanionKey: &owner,
					Severity:     "warning",
					Status:       "open",
					Summary:      "Browser verification paused",
					FaultKey:     "wake_packet_invalid",
					SubjectKey:   "task:alpha",
					DecisionMode: "incident_only",
					NextAction:   "review wake packet evidence",
				},
			},
			Recoveries: []overview.RecoverySummary{
				{
					RecoveryID:   1,
					RunID:        7,
					Status:       "running",
					Strategy:     "self_heal",
					FaultKey:     "projection_stale",
					SubjectKey:   "doctor",
					DecisionMode: "playbook",
					ActionName:   "refresh_projection_surface",
					NextAction:   "monitor recovery result",
				},
			},
		},
		CompanionSwarms: []overview.CompanionSwarmSummary{
			{
				ParentTaskKey:       "alpha-task",
				ProjectKey:          "alpha",
				CompanionKey:        &owner,
				Status:              "running",
				ActiveChildRunCount: 1,
				BacklogCount:        0,
			},
		},
		Memory: overview.MemoryLane{
			Wiring: overview.WiringLive,
			Count:  1,
			Recent: []overview.MemorySummary{
				{
					ID:         1,
					MemoryType: "operator_note",
					Scope:      "global",
					ScopeKey:   "global",
					Summary:    "Remember this overview state",
				},
			},
		},
		IntakeInbox: overview.IntakeInboxLane{
			Wiring:           overview.WiringLive,
			Source:           "task_intakes",
			Status:           "linked_evidence",
			Note:             "task_intakes are linked intake evidence; no raw governed intake items are currently present",
			ReviewQueueCount: 1,
			Items: []overview.IntakeEvidenceSummary{
				{
					IntakeID:       3,
					Source:         "n8n",
					IntakeType:     "ci_failure",
					DedupKey:       "ci_failure:alpha:42",
					RequestedBy:    "n8n",
					ProjectKey:     "alpha",
					InitiativeKey:  &project,
					CompanionKey:   &owner,
					WorkItemKey:    "alpha-task",
					WorkItemStatus: "blocked",
				},
			},
		},
		KnowledgeContextPacks: overview.KnowledgeContextPackLane{
			Wiring:              overview.WiringLive,
			ReviewRequiredCount: 1,
		},
		AutomationTriggers: overview.AutomationTriggerLane{
			Wiring: overview.WiringLive,
			Items: []overview.AutomationTriggerSummary{
				{
					TriggerID:        42,
					InitiativeKey:    &project,
					CompanionKey:     &owner,
					TargetProjectKey: "alpha",
					Title:            "Review automation trigger lane",
					Status:           "active",
					DueStatus:        "due",
					NextDueAt:        "2026-04-25T09:00:00Z",
				},
			},
		},
	}
}

func TestRenderRecentWorkMergedFeed(t *testing.T) {
	t.Parallel()
	view := sampleOverview()
	out := renderRecentWork(view, 80, 5)
	if !strings.Contains(out, "Recent Work") {
		t.Fatalf("missing title: %q", out)
	}
}

func TestRenderWorkItemsTable(t *testing.T) {
	t.Parallel()
	view := sampleOverview()
	out := renderWorkItems(view, 80, 5)
	if !strings.Contains(out, "Work Items") {
		t.Fatalf("missing title: %q", out)
	}
	if !strings.Contains(out, "alpha-task") {
		t.Fatalf("missing work item: %q", out)
	}
}

func TestRenderInitiativesTable(t *testing.T) {
	t.Parallel()
	view := sampleOverview()
	out := renderInitiatives(view, 80, 5)
	if !strings.Contains(out, "Initiatives") {
		t.Fatalf("missing title: %q", out)
	}
	if !strings.Contains(out, "alpha") {
		t.Fatalf("missing initiative: %q", out)
	}
}

func TestRenderCompanionsTable(t *testing.T) {
	t.Parallel()
	view := sampleOverview()
	out := renderCompanions(view, 80, 5)
	if !strings.Contains(out, "Companions") {
		t.Fatalf("missing title: %q", out)
	}
	if !strings.Contains(out, "primary") {
		t.Fatalf("missing companion: %q", out)
	}
}

func TestRenderReviewQueue(t *testing.T) {
	t.Parallel()
	view := sampleOverview()
	out := renderReviewQueue(view, 80, 1)
	if !strings.Contains(out, "Review Queue:") {
		t.Fatalf("review queue = %q", out)
	}
	out = renderReviewQueue(view, 80, 3)
	if !strings.Contains(out, "Review Queue") {
		t.Fatalf("expanded review queue missing title: %q", out)
	}
}

func TestRenderSystem(t *testing.T) {
	t.Parallel()
	view := sampleOverview()
	out := renderSystem(view, 80, 1)
	if !strings.Contains(out, "skills") {
		t.Fatalf("system = %q", out)
	}
	out = renderSystem(view, 80, 3)
	if !strings.Contains(out, "System") {
		t.Fatalf("expanded system missing title: %q", out)
	}
}

func TestRenderActiveExecutionFallbackRespectsHeight(t *testing.T) {
	t.Parallel()
	view := sampleOverview()
	// Force fallback list mode by using height=2 (tableHeight=1)
	out := renderActiveExecution(view, 80, 2)
	lines := strings.Split(out, "\n")
	// Title + up to tableHeight items = up to 2 lines
	if len(lines) > 2 {
		t.Fatalf("expected at most 2 lines, got %d: %q", len(lines), out)
	}
}

func TestRenderWorkItemsFallbackRespectsHeight(t *testing.T) {
	t.Parallel()
	view := sampleOverview()
	out := renderWorkItems(view, 80, 2)
	lines := strings.Split(out, "\n")
	if len(lines) > 2 {
		t.Fatalf("expected at most 2 lines, got %d: %q", len(lines), out)
	}
}

func TestRenderInitiativesFallbackRespectsHeight(t *testing.T) {
	t.Parallel()
	view := sampleOverview()
	out := renderInitiatives(view, 80, 2)
	lines := strings.Split(out, "\n")
	if len(lines) > 2 {
		t.Fatalf("expected at most 2 lines, got %d: %q", len(lines), out)
	}
}

func TestRenderCompanionsFallbackRespectsHeight(t *testing.T) {
	t.Parallel()
	view := sampleOverview()
	out := renderCompanions(view, 80, 2)
	lines := strings.Split(out, "\n")
	if len(lines) > 2 {
		t.Fatalf("expected at most 2 lines, got %d: %q", len(lines), out)
	}
}

func TestFormatTUITimeParsesUTCAndFormatsLocal(t *testing.T) {
	t.Parallel()
	// Input is UTC; output should be local-time formatted mm/dd HH:MM:SS
	got := formatTUITime("2026-04-23T00:00:00Z")
	if got == "2026-04-23T00:00" {
		t.Fatalf("formatTUITime still returning truncated raw string: %q", got)
	}
	// Expected local format: 04/22 HH:MM:SS (assuming negative timezone offset)
	// We can't assert exact value without knowing the test runner's timezone,
	// but we can assert the format pattern: two digits / two digits space two digits : two digits : two digits
	if len(got) != 14 || got[2] != '/' || got[5] != ' ' || got[8] != ':' || got[11] != ':' {
		t.Fatalf("formatTUITime returned unexpected format: %q", got)
	}
}

func TestFormatTUITimeFallsBackToTruncationOnInvalidInput(t *testing.T) {
	t.Parallel()
	got := formatTUITime("not-a-timestamp")
	if got != "not-a-timestamp" {
		t.Fatalf("formatTUITime fallback = %q, want original string", got)
	}
	long := formatTUITime("2026-05-19 03:38:00")
	if long != "2026-05-19 03:38" {
		t.Fatalf("formatTUITime fallback truncation = %q, want %q", long, "2026-05-19 03:38")
	}
}
