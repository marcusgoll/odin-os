package blockers

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"odin-os/internal/store/sqlite"
)

func TestService_CreateBlocker(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "odin.db")
	store, err := sqlite.Open(dbPath)
	require.NoError(t, err)
	require.NoError(t, store.Migrate(ctx))

	workspace, err := store.CreateWorkspace(ctx, sqlite.CreateWorkspaceParams{
		Key:                 "test-ws",
		Name:                "Test Workspace",
		OwnerRef:            "operator",
		DefaultCompanionKey: "primary",
		Status:              "active",
	})
	require.NoError(t, err)

	project, err := store.CreateProject(ctx, sqlite.CreateProjectParams{
		Key:           "odin-core",
		Name:          "Odin Core",
		Scope:         "odin-core",
		GitRoot:       "/home/orchestrator/odin-os",
		DefaultBranch: "main",
		GitHubRepo:    "example/odin-os",
		ManifestPath:  "config/projects.yaml",
	})
	require.NoError(t, err)

	companion, err := store.UpsertCompanion(ctx, sqlite.UpsertCompanionParams{
		WorkspaceID:         workspace.ID,
		Key:                 "test-companion",
		Title:               "Test Companion",
		Kind:                "assistant",
		Charter:             "Helpful assistant",
		Status:              "active",
		InitiativeScopeJSON: `{}`,
		ToolPolicyJSON:      `{}`,
		MemoryPolicyJSON:    `{}`,
		PlanningPolicyJSON:  `{}`,
	})
	require.NoError(t, err)

	task, err := store.CreateTask(ctx, sqlite.CreateTaskParams{
		ProjectID:   project.ID,
		Key:         "task-01",
		Title:       "Test Task",
		Status:      "queued",
		Scope:       "odin-core",
		RequestedBy: "operator",
		WorkspaceID: &workspace.ID,
	})
	require.NoError(t, err)

	svc := Service{Store: store}
	blocker, err := svc.CreateBlocker(ctx, CreateBlockerParams{
		TaskID:            task.ID,
		AuthorCompanionID: &companion.ID,
		Summary:           "Need more context",
		Details:           "The requirements are unclear",
	})
	require.NoError(t, err)
	require.Equal(t, "Need more context", blocker.Summary)
	require.Equal(t, "open", blocker.Status)

	blockers, err := svc.ListBlockers(ctx, ListBlockersParams{TaskID: task.ID})
	require.NoError(t, err)
	require.Len(t, blockers, 1)
	require.Equal(t, blocker.ID, blockers[0].ID)
}

func TestService_CreateBlocker_TaskNotFound(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "odin.db")
	store, err := sqlite.Open(dbPath)
	require.NoError(t, err)
	require.NoError(t, store.Migrate(ctx))

	svc := Service{Store: store}
	_, err = svc.CreateBlocker(ctx, CreateBlockerParams{
		TaskID:  99999,
		Summary: "Need more context",
		Details: "The requirements are unclear",
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "task not found")
}

func TestService_ResolveBlocker(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "odin.db")
	store, err := sqlite.Open(dbPath)
	require.NoError(t, err)
	require.NoError(t, store.Migrate(ctx))

	workspace, err := store.CreateWorkspace(ctx, sqlite.CreateWorkspaceParams{
		Key:                 "test-ws",
		Name:                "Test Workspace",
		OwnerRef:            "operator",
		DefaultCompanionKey: "primary",
		Status:              "active",
	})
	require.NoError(t, err)

	project, err := store.CreateProject(ctx, sqlite.CreateProjectParams{
		Key:           "odin-core",
		Name:          "Odin Core",
		Scope:         "odin-core",
		GitRoot:       "/home/orchestrator/odin-os",
		DefaultBranch: "main",
		GitHubRepo:    "example/odin-os",
		ManifestPath:  "config/projects.yaml",
	})
	require.NoError(t, err)

	companion, err := store.UpsertCompanion(ctx, sqlite.UpsertCompanionParams{
		WorkspaceID:         workspace.ID,
		Key:                 "test-companion",
		Title:               "Test Companion",
		Kind:                "assistant",
		Charter:             "Helpful assistant",
		Status:              "active",
		InitiativeScopeJSON: `{}`,
		ToolPolicyJSON:      `{}`,
		MemoryPolicyJSON:    `{}`,
		PlanningPolicyJSON:  `{}`,
	})
	require.NoError(t, err)

	task, err := store.CreateTask(ctx, sqlite.CreateTaskParams{
		ProjectID:   project.ID,
		Key:         "task-01",
		Title:       "Test Task",
		Status:      "queued",
		Scope:       "odin-core",
		RequestedBy: "operator",
		WorkspaceID: &workspace.ID,
	})
	require.NoError(t, err)

	svc := Service{Store: store}
	blocker, err := svc.CreateBlocker(ctx, CreateBlockerParams{
		TaskID:            task.ID,
		AuthorCompanionID: &companion.ID,
		Summary:           "Need more context",
		Details:           "The requirements are unclear",
	})
	require.NoError(t, err)

	resolved, err := svc.ResolveBlocker(ctx, ResolveBlockerParams{
		ID:                    blocker.ID,
		ResolvedByCompanionID: &companion.ID,
	})
	require.NoError(t, err)
	require.Equal(t, "resolved", resolved.Status)
	require.NotNil(t, resolved.ResolvedAt)
	require.NotNil(t, resolved.ResolvedByCompanionID)
	require.Equal(t, companion.ID, *resolved.ResolvedByCompanionID)
}
