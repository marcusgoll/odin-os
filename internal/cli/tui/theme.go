package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

var (
	colorHeader = lipgloss.AdaptiveColor{Dark: "#58a6ff", Light: "#0969da"}
	colorTitle  = lipgloss.AdaptiveColor{Dark: "#f0883e", Light: "#bc4c00"}
	colorGreen  = lipgloss.AdaptiveColor{Dark: "#238636", Light: "#1a7f37"}
	colorYellow = lipgloss.AdaptiveColor{Dark: "#9e8c00", Light: "#7d4e00"}
	colorRed    = lipgloss.AdaptiveColor{Dark: "#da3633", Light: "#cf222e"}
	colorGray   = lipgloss.AdaptiveColor{Dark: "#484f58", Light: "#6e7781"}
	colorDim    = lipgloss.AdaptiveColor{Dark: "#8b949e", Light: "#656d76"}
	colorBorder = lipgloss.AdaptiveColor{Dark: "#30363d", Light: "#d0d7de"}
	colorZebra  = lipgloss.AdaptiveColor{Dark: "#161b22", Light: "#f6f8fa"}
)

func headerStyle() lipgloss.Style {
	return lipgloss.NewStyle().Bold(true).Foreground(colorHeader)
}

func titleStyle() lipgloss.Style {
	return lipgloss.NewStyle().Bold(true).Foreground(colorTitle)
}

func dimStyle() lipgloss.Style {
	return lipgloss.NewStyle().Foreground(colorDim)
}

func badgeStyle(bg lipgloss.TerminalColor) lipgloss.Style {
	return lipgloss.NewStyle().
		Background(bg).
		Foreground(lipgloss.Color("#ffffff")).
		Padding(0, 1).
		Bold(true)
}

func blockerBadgeStyle() lipgloss.Style {
	return lipgloss.NewStyle().Foreground(colorRed)
}

func badgeForStatus(status string) string {
	s := strings.ToLower(strings.TrimSpace(status))
	switch s {
	case "running", "open", "ready", "active", "queued", "new", "in_progress":
		return badgeStyle(colorGreen).Render("OPEN")
	case "blocked", "pending", "waiting", "warning", "stalled", "paused":
		return badgeStyle(colorYellow).Render("BLOCKED")
	case "failed", "incident", "error", "errored", "canceled", "cancelled", "timeout", "dead":
		return badgeStyle(colorRed).Render("FAILED")
	case "completed", "done", "success", "resolved", "closed":
		return badgeStyle(colorGreen).Render("DONE")
	default:
		return badgeStyle(colorGray).Render(strings.ToUpper(truncateWidth(s, 7)))
	}
}
