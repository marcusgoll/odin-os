package projections_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"odin-os/internal/runtime/projections"
	"odin-os/internal/store/sqlite"
)

func TestListTaskCommentCounts(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "odin.db")
	store, err := sqlite.Open(dbPath)
	require.NoError(t, err)
	require.NoError(t, store.Migrate(ctx))

	workspace, err := store.GetWorkspaceByKey(ctx, "default")
	require.NoError(t, err)

	project, err := store.CreateProject(ctx, sqlite.CreateProjectParams{
		Key:           "alpha",
		Name:          "Alpha",
		Scope:         "project",
		GitRoot:       "/tmp/alpha",
		DefaultBranch: "main",
	})
	require.NoError(t, err)

	task, err := store.CreateTask(ctx, sqlite.CreateTaskParams{
		ProjectID:   project.ID,
		Key:         "alpha-task",
		Title:       "Alpha task",
		Status:      "open",
		Scope:       "project",
		RequestedBy: "operator",
	})
	require.NoError(t, err)

	companion, err := store.UpsertCompanion(ctx, sqlite.UpsertCompanionParams{
		WorkspaceID: workspace.ID,
		Key:         "marcus",
		Title:       "Marcus",
		Kind:        "assistant",
		Charter:     "test",
		Status:      "active",
	})
	require.NoError(t, err)

	_, err = store.CreateTaskComment(ctx, sqlite.CreateTaskCommentParams{
		TaskID:            task.ID,
		AuthorCompanionID: &companion.ID,
		Body:              "This looks good",
	})
	require.NoError(t, err)

	counts, err := projections.ListTaskCommentCounts(ctx, store.DB())
	require.NoError(t, err)
	require.Len(t, counts, 1)
	require.Equal(t, task.ID, counts[0].TaskID)
	require.Equal(t, 1, counts[0].Count)
}

func TestListTaskBlockerCounts(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "odin.db")
	store, err := sqlite.Open(dbPath)
	require.NoError(t, err)
	require.NoError(t, store.Migrate(ctx))

	workspace, err := store.GetWorkspaceByKey(ctx, "default")
	require.NoError(t, err)

	project, err := store.CreateProject(ctx, sqlite.CreateProjectParams{
		Key:           "alpha",
		Name:          "Alpha",
		Scope:         "project",
		GitRoot:       "/tmp/alpha",
		DefaultBranch: "main",
	})
	require.NoError(t, err)

	task, err := store.CreateTask(ctx, sqlite.CreateTaskParams{
		ProjectID:   project.ID,
		Key:         "alpha-task",
		Title:       "Alpha task",
		Status:      "open",
		Scope:       "project",
		RequestedBy: "operator",
	})
	require.NoError(t, err)

	companion, err := store.UpsertCompanion(ctx, sqlite.UpsertCompanionParams{
		WorkspaceID: workspace.ID,
		Key:         "marcus",
		Title:       "Marcus",
		Kind:        "assistant",
		Charter:     "test",
		Status:      "active",
	})
	require.NoError(t, err)

	_, err = store.CreateTaskBlocker(ctx, sqlite.CreateTaskBlockerParams{
		TaskID:            task.ID,
		AuthorCompanionID: &companion.ID,
		Summary:           "Needs review",
		Details:           "Check the implementation",
	})
	require.NoError(t, err)

	counts, err := projections.ListTaskBlockerCounts(ctx, store.DB())
	require.NoError(t, err)
	require.Len(t, counts, 1)
	require.Equal(t, task.ID, counts[0].TaskID)
	require.Equal(t, 1, counts[0].Count)
}
