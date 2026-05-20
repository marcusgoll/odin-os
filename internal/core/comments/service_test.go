package comments

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"odin-os/internal/store/sqlite"
)

func TestService_CreateComment(t *testing.T) {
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
	comment, err := svc.CreateComment(ctx, CreateCommentParams{
		TaskID:            task.ID,
		AuthorCompanionID: &companion.ID,
		Body:              "Hey @test-companion and @invalid_key",
	})
	require.NoError(t, err)
	require.Equal(t, "Hey @test-companion and @invalid_key", comment.Body)

	mentions, err := store.ListTaskCommentMentions(ctx, sqlite.ListTaskCommentMentionsParams{CommentID: comment.ID})
	require.NoError(t, err)
	require.Len(t, mentions, 1)
	require.Equal(t, companion.ID, mentions[0].MentionedCompanionID)
}

func TestService_CreateComment_TaskNotFound(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "odin.db")
	store, err := sqlite.Open(dbPath)
	require.NoError(t, err)
	require.NoError(t, store.Migrate(ctx))

	svc := Service{Store: store}
	_, err = svc.CreateComment(ctx, CreateCommentParams{
		TaskID: 99999,
		Body:   "Hello",
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "task not found")
}
