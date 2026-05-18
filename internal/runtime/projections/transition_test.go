package projections_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"odin-os/internal/runtime/projections"
	"odin-os/internal/store/sqlite"
)

func TestProjectTransitionProjectionIncludesCurrentStateAndLatestReport(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "odin.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()

	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	project, err := store.CreateProject(ctx, sqlite.CreateProjectParams{
		Key:           "alpha",
		Name:          "Alpha",
		Scope:         "project",
		GitRoot:       "/tmp/alpha",
		DefaultBranch: "main",
		ManifestPath:  "config/projects.yaml",
	})
	if err != nil {
		t.Fatalf("CreateProject() error = %v", err)
	}

	if _, err := store.SetProjectTransition(ctx, sqlite.SetProjectTransitionParams{
		ProjectID:          project.ID,
		State:              "compare",
		Controller:         "legacy_odin",
		LimitedActionsJSON: "",
		Notes:              "comparing decisions",
		ChangedBy:          "operator",
	}); err != nil {
		t.Fatalf("SetProjectTransition() error = %v", err)
	}

	if _, err := store.RecordProjectTransitionReport(ctx, sqlite.RecordProjectTransitionReportParams{
		ProjectID:   project.ID,
		ReportType:  "compare_report",
		Summary:     "decision mismatch",
		DetailsJSON: `{"verdict":"mismatch"}`,
	}); err != nil {
		t.Fatalf("RecordProjectTransitionReport() error = %v", err)
	}

	views, err := projections.ListProjectTransitionViews(ctx, store.DB())
	if err != nil {
		t.Fatalf("ListProjectTransitionViews() error = %v", err)
	}

	if len(views) != 1 {
		t.Fatalf("ListProjectTransitionViews() len = %d, want 1", len(views))
	}
	if views[0].TransitionState != "compare" {
		t.Fatalf("TransitionState = %q, want %q", views[0].TransitionState, "compare")
	}
	if views[0].Controller != "legacy_odin" {
		t.Fatalf("Controller = %q, want %q", views[0].Controller, "legacy_odin")
	}
	if views[0].LastReportType != "compare_report" {
		t.Fatalf("LastReportType = %q, want %q", views[0].LastReportType, "compare_report")
	}
	if views[0].LastReportAt == nil {
		t.Fatalf("LastReportAt = nil, want timestamp")
	}
}

func TestProjectTransitionProjectionAvoidsTaskEventFanout(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "odin.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()

	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	project, err := store.CreateProject(ctx, sqlite.CreateProjectParams{
		Key:           "fanout",
		Name:          "Fanout",
		Scope:         "project",
		GitRoot:       "/tmp/fanout",
		DefaultBranch: "main",
		ManifestPath:  "config/projects.yaml",
	})
	if err != nil {
		t.Fatalf("CreateProject() error = %v", err)
	}

	db := store.DB()
	if _, err := db.ExecContext(ctx, `
		WITH RECURSIVE n(value) AS (
			SELECT 1
			UNION ALL
			SELECT value + 1 FROM n WHERE value < 80
		)
		INSERT INTO tasks (project_id, key, title, status, scope, requested_by, created_at, updated_at)
		SELECT ?, 'task-' || value, 'Task ' || value, 'queued', 'project', 'test', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z'
		FROM n
	`, project.ID); err != nil {
		t.Fatalf("seed tasks error = %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		WITH RECURSIVE n(value) AS (
			SELECT 1
			UNION ALL
			SELECT value + 1 FROM n WHERE value < 50000
		)
		INSERT INTO events (stream_type, stream_id, event_type, event_version, scope, project_id, payload_json, occurred_at)
		SELECT 'project', ?, 'test.event', 1, 'project', ?, '{}', '2099-01-01T00:00:00Z'
		FROM n
	`, project.ID, project.ID); err != nil {
		t.Fatalf("seed events error = %v", err)
	}

	queryCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	views, err := projections.ListProjectTransitionViews(queryCtx, db)
	if err != nil {
		t.Fatalf("ListProjectTransitionViews() error = %v", err)
	}
	if len(views) != 1 {
		t.Fatalf("ListProjectTransitionViews() len = %d, want 1", len(views))
	}
	if views[0].TaskCount != 80 || views[0].OpenTaskCount != 80 {
		t.Fatalf("project task counts = %d/%d, want 80/80", views[0].TaskCount, views[0].OpenTaskCount)
	}
	if views[0].LastEventAt == nil || *views[0].LastEventAt != "2099-01-01T00:00:00Z" {
		t.Fatalf("LastEventAt = %v, want seeded timestamp", views[0].LastEventAt)
	}
}
