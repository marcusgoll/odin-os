package tui

import (
	"strings"

	"odin-os/internal/cli/overview"
)

func RenderDashboard(view overview.View, width, height int) string {
	sections := buildSections(view)
	allocated := layout(sections, width, height)
	var out []string
	for i, s := range sections {
		if allocated[i] == 0 {
			continue
		}
		out = append(out, s.Render(width, allocated[i]))
	}
	return strings.Join(out, "\n")
}

func buildSections(view overview.View) []Section {
	return []Section{
		{Name: "Header", Priority: 0, MinHeight: 1, MaxHeight: 1, Render: func(w, h int) string { return renderHeader(view, w, h) }},
		{Name: "Attention", Priority: 1, MinHeight: 1, MaxHeight: 5, Render: func(w, h int) string { return renderAttention(view, w, h) }},
		{Name: "Active Execution", Priority: 2, MinHeight: 1, MaxHeight: 5, Render: func(w, h int) string { return renderActiveExecution(view, w, h) }},
		{Name: "Recent Work", Priority: 3, MinHeight: 1, MaxHeight: 8, Render: func(w, h int) string { return renderRecentWork(view, w, h) }},
		{Name: "Work Items", Priority: 4, MinHeight: 1, MaxHeight: 10, Render: func(w, h int) string { return renderWorkItems(view, w, h) }},
		{Name: "Initiatives", Priority: 5, MinHeight: 1, MaxHeight: 6, Render: func(w, h int) string { return renderInitiatives(view, w, h) }},
		{Name: "Companions", Priority: 6, MinHeight: 1, MaxHeight: 6, Render: func(w, h int) string { return renderCompanions(view, w, h) }},
		{Name: "Review Queue", Priority: 7, MinHeight: 1, MaxHeight: 3, Render: func(w, h int) string { return renderReviewQueue(view, w, h) }},
		{Name: "System", Priority: 8, MinHeight: 1, MaxHeight: 3, Render: func(w, h int) string { return renderSystem(view, w, h) }},
	}
}
