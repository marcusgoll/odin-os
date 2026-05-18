package tui

import (
	"strings"
	"testing"
)

func TestRenderDashboardIncludesAllSections(t *testing.T) {
	t.Parallel()
	view := sampleOverview()
	out := RenderDashboard(view, 80, 40)
	// Header is always rendered
	if !strings.Contains(out, "ODIN") {
		t.Fatalf("dashboard missing header")
	}
	// Attention may be collapsed to summary
	if !strings.Contains(out, "Attention") {
		t.Fatalf("dashboard missing attention")
	}
	// Active Execution may be collapsed to "Active:"
	if !strings.Contains(out, "Active") {
		t.Fatalf("dashboard missing active execution")
	}
	// Recent Work may be collapsed to "Recent:"
	if !strings.Contains(out, "Recent") {
		t.Fatalf("dashboard missing recent work")
	}
	// Work Items table or summary
	if !strings.Contains(out, "Work Items") && !strings.Contains(out, "Work Items:") {
		t.Fatalf("dashboard missing work items")
	}
	// Initiatives table or summary
	if !strings.Contains(out, "Initiatives") && !strings.Contains(out, "Initiatives:") {
		t.Fatalf("dashboard missing initiatives")
	}
	// Companions table or summary
	if !strings.Contains(out, "Companions") && !strings.Contains(out, "Companions:") {
		t.Fatalf("dashboard missing companions")
	}
	// Review Queue
	if !strings.Contains(out, "Review Queue") {
		t.Fatalf("dashboard missing review queue")
	}
	// System
	if !strings.Contains(out, "System") && !strings.Contains(out, "skills") {
		t.Fatalf("dashboard missing system")
	}
}

func TestRenderDashboardCollapsesOnShortTerminal(t *testing.T) {
	t.Parallel()
	view := sampleOverview()
	out := RenderDashboard(view, 80, 10)
	// Should still have header and some top sections
	if !strings.Contains(out, "ODIN") {
		t.Fatalf("dashboard missing header")
	}
}
