package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/lipgloss/table"
	"odin-os/internal/cli/overview"
)

func renderHeader(view overview.View, width, height int) string {
	health := view.Readiness.HealthStatus
	if health == "" {
		health = "unknown"
	}
	freshness := "fresh"
	if view.Observability.Freshness != nil {
		// TODO: check freshness status
	}
	line := fmt.Sprintf("ODIN · workspace:%s · %s · telemetry: %s",
		view.Workspace.WorkspaceKey,
		health,
		freshness,
	)
	return headerStyle().Render(truncateWidth(line, width))
}

func renderAttention(view overview.View, width, height int) string {
	approvals := len(view.Approvals)
	incidents := len(view.Observability.Incidents)
	blocked := len(view.Observability.BlockedWork)
	failed := len(view.Observability.RecoveryGuidance)
	recoveries := len(view.Observability.Recoveries)
	blockedSwarms := countBlockedSwarms(view.CompanionSwarms)

	if height == 1 {
		summary := fmt.Sprintf("Attention: %d approvals, %d incidents, %d blocked, %d failed", approvals, incidents, blocked, failed)
		if recoveries > 0 {
			summary += fmt.Sprintf(", %d recoveries", recoveries)
		}
		if blockedSwarms > 0 {
			summary += fmt.Sprintf(", %d blocked swarms", blockedSwarms)
		}
		return dimStyle().Render(truncateWidth(summary, width))
	}

	var lines []string
	lines = append(lines, titleStyle().Render("Attention"))

	// Build action items sorted by severity
	type actionItem struct {
		badge string
		line  string
	}
	var items []actionItem

	for _, f := range view.Observability.RecoveryGuidance {
		items = append(items, actionItem{badge: badgeStyle(colorRed).Render("FAILED"), line: fmt.Sprintf("work_item=%s decision=%s", f.WorkItemKey, f.Decision)})
	}
	for _, inc := range view.Observability.Incidents {
		items = append(items, actionItem{badge: badgeStyle(colorRed).Render("INCIDENT"), line: fmt.Sprintf("work_item=%s severity=%s", inc.WorkItemKey, inc.Severity)})
	}
	for _, a := range view.Approvals {
		items = append(items, actionItem{badge: badgeStyle(colorYellow).Render("APPROVAL"), line: fmt.Sprintf("work_item=%s status=%s", a.WorkItemKey, a.Status)})
	}
	for _, b := range view.Observability.BlockedWork {
		items = append(items, actionItem{badge: badgeStyle(colorYellow).Render("BLOCKED"), line: fmt.Sprintf("work_item=%s reason=%s", b.WorkItemKey, b.Reason)})
	}
	for _, r := range view.Observability.Recoveries {
		items = append(items, actionItem{badge: badgeStyle(colorGray).Render("RECOVERY"), line: fmt.Sprintf("run=%d status=%s", r.RunID, r.Status)})
	}
	for _, s := range view.CompanionSwarms {
		if strings.TrimSpace(s.BlockedReason) != "" {
			items = append(items, actionItem{badge: badgeStyle(colorYellow).Render("SWARM"), line: fmt.Sprintf("swarm=%s reason=%s", s.ParentTaskKey, s.BlockedReason)})
		}
	}

	maxItems := height - 1
	for i, item := range items {
		if i >= maxItems {
			break
		}
		line := item.badge + " " + item.line
		lines = append(lines, truncateWidth(line, width))
	}

	return strings.Join(lines, "\n")
}

func renderActiveExecution(view overview.View, width, height int) string {
	runs := len(view.Observability.ActiveRuns)
	swarms := len(view.CompanionSwarms)

	if height == 1 {
		return dimStyle().Render(fmt.Sprintf("Active: %d runs, %d swarms", runs, swarms))
	}

	var lines []string
	lines = append(lines, titleStyle().Render("Active Execution"))

	// Table height = remaining lines after title
	tableHeight := height - 1
	if tableHeight < 4 {
		// Not enough room for a real table, render list
		for i, r := range view.Observability.ActiveRuns {
			if i >= tableHeight {
				break
			}
			lines = append(lines, fmt.Sprintf("run=%d work_item=%s status=%s", r.RunID, r.WorkItemKey, r.Status))
		}
		return strings.Join(lines, "\n")
	}

	// Calculate max rows: header(1) + separator(1) + rows(N) + bottom(1) = N+3
	maxRows := tableHeight - 3
	if maxRows < 1 {
		maxRows = 1
	}

	var rows [][]string
	for _, r := range view.Observability.ActiveRuns {
		if len(rows) >= maxRows {
			break
		}
		companion := "-"
		if r.CompanionKey != nil {
			companion = *r.CompanionKey
		}
		rows = append(rows, []string{
			fmt.Sprintf("%d", r.RunID),
			r.WorkItemKey,
			r.ProjectKey,
			companion,
			r.Executor,
			badgeForStatus(r.Status),
		})
	}
	for _, s := range view.CompanionSwarms {
		if len(rows) >= maxRows {
			break
		}
		companion := "-"
		if s.CompanionKey != nil {
			companion = *s.CompanionKey
		}
		rows = append(rows, []string{
			"swarm:" + s.ParentTaskKey,
			s.Title,
			s.ProjectKey,
			companion,
			"-",
			badgeForStatus(s.Status),
		})
	}

	if len(rows) == 0 {
		lines = append(lines, dimStyle().Render("none"))
		return strings.Join(lines, "\n")
	}

	t := table.New().
		Border(lipgloss.NormalBorder()).
		BorderStyle(lipgloss.NewStyle().Foreground(colorBorder)).
		Headers("RUN", "WORK ITEM", "PROJECT", "COMPANION", "EXECUTOR", "STATUS").
		Rows(rows...).
		Width(width).
		StyleFunc(func(row, col int) lipgloss.Style {
			if row == table.HeaderRow {
				return lipgloss.NewStyle().Bold(true).Foreground(colorHeader)
			}
			if row%2 == 0 {
				return lipgloss.NewStyle().Background(colorZebra)
			}
			return lipgloss.NewStyle()
		})

	lines = append(lines, t.Render())
	return strings.Join(lines, "\n")
}

func countBlockedSwarms(swarms []overview.CompanionSwarmSummary) int {
	count := 0
	for _, s := range swarms {
		if strings.TrimSpace(s.BlockedReason) != "" {
			count++
		}
	}
	return count
}

func truncateWidth(text string, width int) string {
	if width <= 0 {
		return text
	}
	runes := []rune(text)
	// Simple truncation; lipgloss handles rune widths better but this is a fallback
	if len(runes) > width {
		return string(runes[:width-3]) + "..."
	}
	return text
}

func formatTUITime(ts string) string {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		if len(ts) > 16 {
			return ts[:16]
		}
		return ts
	}
	return t.Local().Format("01/02 15:04:05")
}

func renderRecentWork(view overview.View, width, height int) string {
	totalEvents := len(view.Observability.ActivityLog) + len(view.SkillActivity.Recent) + len(view.IntakeInbox.Items)

	if height == 1 {
		return dimStyle().Render(fmt.Sprintf("Recent: %d events", totalEvents))
	}

	var lines []string
	lines = append(lines, titleStyle().Render("Recent Work"))

	type event struct {
		timestamp string
		line      string
		tag       string
	}

	var events []event
	for _, e := range view.Observability.ActivityLog {
		events = append(events, event{timestamp: e.OccurredAt, line: e.Summary, tag: "activity"})
	}
	for _, e := range view.SkillActivity.Recent {
		events = append(events, event{timestamp: e.OccurredAt, line: fmt.Sprintf("skill=%s operation=%s outcome=%s", e.SkillKey, e.Operation, e.Outcome), tag: "skill"})
	}
	for _, e := range view.IntakeInbox.Items {
		events = append(events, event{timestamp: e.CreatedAt, line: fmt.Sprintf("intake=%s source=%s type=%s work_item=%s", e.DedupKey, e.Source, e.IntakeType, e.WorkItemKey), tag: "intake"})
	}

	sort.Slice(events, func(i, j int) bool {
		return events[i].timestamp > events[j].timestamp
	})

	maxItems := height - 1
	for i, e := range events {
		if i >= maxItems {
			break
		}
		ts := formatTUITime(e.timestamp)
		tagBadge := badgeStyle(colorGray).Render(e.tag)
		line := dimStyle().Render(ts) + " " + truncateWidth(e.line, width-len(ts)-len(e.tag)-4) + " " + tagBadge
		lines = append(lines, line)
	}

	if len(events) == 0 {
		lines = append(lines, dimStyle().Render("none"))
	}

	return strings.Join(lines, "\n")
}

func renderWorkItems(view overview.View, width, height int) string {
	openCount := len(view.WorkItems)

	if height == 1 {
		return dimStyle().Render(fmt.Sprintf("Work Items: %d open", openCount))
	}

	var lines []string
	lines = append(lines, titleStyle().Render("Work Items"))

	tableHeight := height - 1
	if tableHeight < 4 {
		for i, item := range view.WorkItems {
			if i >= tableHeight {
				break
			}
			lines = append(lines, fmt.Sprintf("%s %s", item.WorkItemKey, item.Status))
		}
		return strings.Join(lines, "\n")
	}

	maxRows := tableHeight - 3
	if maxRows < 1 {
		maxRows = 1
	}

	var rows [][]string
	for _, item := range view.WorkItems {
		if len(rows) >= maxRows {
			break
		}
		companion := "-"
		if item.CompanionDisplay != nil {
			companion = fmt.Sprintf("%s %s", item.CompanionDisplay.Icon, item.CompanionDisplay.Name)
		} else if item.CompanionKey != nil {
			companion = *item.CompanionKey
		}
		status := badgeForStatus(item.Status)
		runStatus := badgeForStatus(item.CurrentRunStatus)

		comments := ""
		if item.CommentCount > 0 {
			comments = fmt.Sprintf("💬 %d", item.CommentCount)
		}

		blockers := ""
		if item.OpenBlockerCount > 0 {
			blockers = blockerBadgeStyle().Render(fmt.Sprintf("🚧 %d", item.OpenBlockerCount))
		}

		rows = append(rows, []string{
			item.WorkItemKey,
			truncateWidth(item.Title, 20),
			status,
			companion,
			runStatus,
			comments,
			blockers,
		})
	}

	if len(rows) == 0 {
		lines = append(lines, dimStyle().Render("none"))
		return strings.Join(lines, "\n")
	}

	t := table.New().
		Border(lipgloss.NormalBorder()).
		BorderStyle(lipgloss.NewStyle().Foreground(colorBorder)).
		Headers("KEY", "TITLE", "STATUS", "COMPANION", "RUN", "COMMENTS", "BLOCKERS").
		Rows(rows...).
		Width(width).
		StyleFunc(func(row, col int) lipgloss.Style {
			if row == table.HeaderRow {
				return lipgloss.NewStyle().Bold(true).Foreground(colorHeader)
			}
			if row%2 == 0 {
				return lipgloss.NewStyle().Background(colorZebra)
			}
			return lipgloss.NewStyle()
		})

	lines = append(lines, t.Render())
	return strings.Join(lines, "\n")
}

func renderInitiatives(view overview.View, width, height int) string {
	count := len(view.Initiatives)

	if height == 1 {
		return dimStyle().Render(fmt.Sprintf("Initiatives: %d active", count))
	}

	var lines []string
	lines = append(lines, titleStyle().Render("Initiatives"))

	tableHeight := height - 1
	if tableHeight < 4 {
		for i, init := range view.Initiatives {
			if i >= tableHeight {
				break
			}
			lines = append(lines, fmt.Sprintf("%s %s", init.InitiativeKey, init.Status))
		}
		return strings.Join(lines, "\n")
	}

	maxRows := tableHeight - 3
	if maxRows < 1 {
		maxRows = 1
	}

	var rows [][]string
	for _, init := range view.Initiatives {
		if len(rows) >= maxRows {
			break
		}
		owner := "-"
		if init.OwnerCompanionKey != nil {
			owner = *init.OwnerCompanionKey
		}
		rows = append(rows, []string{
			init.InitiativeKey,
			truncateWidth(init.Title, 24),
			badgeForStatus(init.Status),
			owner,
			fmt.Sprintf("%d", init.OpenWorkItemCount),
			fmt.Sprintf("%d", init.ActiveRunCount),
			fmt.Sprintf("%d", init.PendingApprovalCount),
		})
	}

	if len(rows) == 0 {
		lines = append(lines, dimStyle().Render("none"))
		return strings.Join(lines, "\n")
	}

	t := table.New().
		Border(lipgloss.NormalBorder()).
		BorderStyle(lipgloss.NewStyle().Foreground(colorBorder)).
		Headers("KEY", "TITLE", "STATUS", "OWNER", "OPEN", "RUNS", "APPR").
		Rows(rows...).
		Width(width).
		StyleFunc(func(row, col int) lipgloss.Style {
			if row == table.HeaderRow {
				return lipgloss.NewStyle().Bold(true).Foreground(colorHeader)
			}
			if row%2 == 0 {
				return lipgloss.NewStyle().Background(colorZebra)
			}
			return lipgloss.NewStyle()
		})

	lines = append(lines, t.Render())
	return strings.Join(lines, "\n")
}

func renderCompanions(view overview.View, width, height int) string {
	count := len(view.Companions.Items)

	if height == 1 {
		return dimStyle().Render(fmt.Sprintf("Companions: %d active", count))
	}

	var lines []string
	lines = append(lines, titleStyle().Render("Companions"))

	tableHeight := height - 1
	if tableHeight < 4 {
		for i, c := range view.Companions.Items {
			if i >= tableHeight {
				break
			}
			lines = append(lines, fmt.Sprintf("%s %s", c.CompanionKey, c.Status))
		}
		return strings.Join(lines, "\n")
	}

	maxRows := tableHeight - 3
	if maxRows < 1 {
		maxRows = 1
	}

	var rows [][]string
	for _, c := range view.Companions.Items {
		if len(rows) >= maxRows {
			break
		}
		rows = append(rows, []string{
			c.CompanionKey,
			truncateWidth(c.Title, 24),
			c.Kind,
			fmt.Sprintf("%d", c.OpenWorkItemCount),
			fmt.Sprintf("%d", c.ActiveRunCount),
			fmt.Sprintf("%d", c.BlockedWorkItemCount),
		})
	}

	if len(rows) == 0 {
		lines = append(lines, dimStyle().Render("none"))
		return strings.Join(lines, "\n")
	}

	t := table.New().
		Border(lipgloss.NormalBorder()).
		BorderStyle(lipgloss.NewStyle().Foreground(colorBorder)).
		Headers("KEY", "TITLE", "KIND", "OPEN", "RUNS", "BLOCKED").
		Rows(rows...).
		Width(width).
		StyleFunc(func(row, col int) lipgloss.Style {
			if row == table.HeaderRow {
				return lipgloss.NewStyle().Bold(true).Foreground(colorHeader)
			}
			if row%2 == 0 {
				return lipgloss.NewStyle().Background(colorZebra)
			}
			return lipgloss.NewStyle()
		})

	lines = append(lines, t.Render())
	return strings.Join(lines, "\n")
}

func renderReviewQueue(view overview.View, width, height int) string {
	q := view.ReviewQueue
	if height == 1 {
		return dimStyle().Render(fmt.Sprintf(
			"Review Queue: %d total (%d intake, %d goals, %d approvals, %d knowledge, %d skills, %d failed)",
			q.TotalCount, q.IntakeCount, q.GoalCount, q.ApprovalCount, q.KnowledgeCount, q.SkillArtifactCount, q.FailedWorkCount,
		))
	}

	var lines []string
	lines = append(lines, titleStyle().Render("Review Queue"))
	lines = append(lines, dimStyle().Render(fmt.Sprintf(
		"total=%d intake=%d goals=%d approvals=%d knowledge=%d skills=%d failed=%d",
		q.TotalCount, q.IntakeCount, q.GoalCount, q.ApprovalCount, q.KnowledgeCount, q.SkillArtifactCount, q.FailedWorkCount,
	)))
	return strings.Join(lines, "\n")
}

func renderSystem(view overview.View, width, height int) string {
	cat := view.CapabilityCatalog
	mem := view.Memory
	triggers := view.AutomationTriggers
	notif := view.Notifications

	if height == 1 {
		return dimStyle().Render(fmt.Sprintf(
			"System: %d skills, %d workflows, %d tools · %d memories · %d triggers · %d unread",
			cat.SkillCount, cat.WorkflowCount, cat.ToolCount, mem.Count, len(triggers.Items), notif.InAppUnreadCount,
		))
	}

	var lines []string
	lines = append(lines, titleStyle().Render("System"))
	lines = append(lines, dimStyle().Render(fmt.Sprintf(
		"catalog: %d agents, %d skills, %d workflows, %d commands, %d tools",
		cat.AgentDefinitionCount, cat.SkillCount, cat.WorkflowCount, cat.CommandCount, cat.ToolCount,
	)))
	lines = append(lines, dimStyle().Render(fmt.Sprintf(
		"memory: %d items · triggers: %d enabled · notifications: %d unread · devices: %d",
		mem.Count, len(triggers.Items), notif.InAppUnreadCount, notif.ActiveDeviceCount,
	)))
	return strings.Join(lines, "\n")
}
