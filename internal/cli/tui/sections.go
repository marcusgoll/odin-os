package tui

import (
	"fmt"
	"strings"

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
		for _, r := range view.Observability.ActiveRuns {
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
