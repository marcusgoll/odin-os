package integration_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTaskCommentsAndBlockersPagination(t *testing.T) {
	t.Parallel()

	sourceRepoRoot := projectRoot(t)
	repoRoot := createCLIRepoRootWithPreferredExecutor(t, "codex_headless")
	runtimeRoot := t.TempDir()
	odinBinary := buildOdinBinary(t, sourceRepoRoot)

	var output string
	var err error

	// Create a companion.
	output, err = runOdinCommand(
		t,
		repoRoot,
		odinBinary,
		runtimeRoot,
		nil,
		"",
		"companion", "create",
		"--kind", "assistant",
		"--key", "test-companion",
		"--title", "Test Companion",
		"--json",
	)
	require.NoError(t, err, "companion create failed: %s", output)

	// Create a task.
	output, err = runOdinCommand(
		t,
		repoRoot,
		odinBinary,
		runtimeRoot,
		nil,
		"",
		"task", "create",
		"--project", "alpha-cli",
		"--title", "Pagination test task",
		"--json",
	)
	require.NoError(t, err, "task create failed: %s", output)

	var taskCreate struct {
		ID     int64  `json:"id"`
		Key    string `json:"key"`
		Status string `json:"status"`
	}
	require.NoError(t, json.Unmarshal([]byte(output), &taskCreate))
	require.NotZero(t, taskCreate.ID)

	// Create 6 comments.
	for i := 0; i < 6; i++ {
		output, err = runOdinCommand(
			t,
			repoRoot,
			odinBinary,
			runtimeRoot,
			nil,
			"",
			"companion", "comment",
			"--project", "alpha-cli",
			"--task", taskCreate.Key,
			"--text", fmt.Sprintf("comment number %d", i+1),
			"--json",
		)
		require.NoError(t, err, "companion comment %d failed: %s", i+1, output)
	}

	// Create 6 blockers.
	for i := 0; i < 6; i++ {
		output, err = runOdinCommand(
			t,
			repoRoot,
			odinBinary,
			runtimeRoot,
			nil,
			"",
			"companion", "block",
			"--project", "alpha-cli",
			"--task", taskCreate.Key,
			"--summary", fmt.Sprintf("blocker number %d", i+1),
			"--json",
		)
		require.NoError(t, err, "companion block %d failed: %s", i+1, output)
	}

	// --- Comments pagination ---

	// Page 1: limit=3, offset=0
	output, err = runOdinCommand(
		t,
		repoRoot,
		odinBinary,
		runtimeRoot,
		nil,
		"",
		"task", "comments",
		"--project", "alpha-cli",
		"--task", taskCreate.Key,
		"--limit", "3",
		"--offset", "0",
		"--json",
	)
	require.NoError(t, err, "task comments page 1 failed: %s", output)

	var commentsPage1 struct {
		TaskKey  string `json:"task_key"`
		Comments []struct {
			ID   int64  `json:"id"`
			Body string `json:"body"`
		} `json:"comments"`
	}
	require.NoError(t, json.Unmarshal([]byte(output), &commentsPage1))
	require.Len(t, commentsPage1.Comments, 3)
	require.Equal(t, taskCreate.Key, commentsPage1.TaskKey)
	require.True(t, strings.Contains(commentsPage1.Comments[0].Body, "comment number"))

	// Page 2: limit=3, offset=3
	output, err = runOdinCommand(
		t,
		repoRoot,
		odinBinary,
		runtimeRoot,
		nil,
		"",
		"task", "comments",
		"--project", "alpha-cli",
		"--task", taskCreate.Key,
		"--limit", "3",
		"--offset", "3",
		"--json",
	)
	require.NoError(t, err, "task comments page 2 failed: %s", output)

	var commentsPage2 struct {
		TaskKey  string `json:"task_key"`
		Comments []struct {
			ID   int64  `json:"id"`
			Body string `json:"body"`
		} `json:"comments"`
	}
	require.NoError(t, json.Unmarshal([]byte(output), &commentsPage2))
	require.Len(t, commentsPage2.Comments, 3)
	require.Equal(t, taskCreate.Key, commentsPage2.TaskKey)

	// Ensure pages are disjoint.
	page1IDs := make(map[int64]bool)
	for _, c := range commentsPage1.Comments {
		page1IDs[c.ID] = true
	}
	for _, c := range commentsPage2.Comments {
		require.False(t, page1IDs[c.ID], "comment ID %d appeared in both pages", c.ID)
	}

	// Limit clamping: request 1000, should get 6 (all) because store max is 50 and we only have 6.
	// Actually the store clamps to 50, but we only have 6, so we get 6.
	output, err = runOdinCommand(
		t,
		repoRoot,
		odinBinary,
		runtimeRoot,
		nil,
		"",
		"task", "comments",
		"--project", "alpha-cli",
		"--task", taskCreate.Key,
		"--limit", "1000",
		"--offset", "0",
		"--json",
	)
	require.NoError(t, err, "task comments large limit failed: %s", output)

	var commentsLarge struct {
		Comments []struct {
			ID int64 `json:"id"`
		} `json:"comments"`
	}
	require.NoError(t, json.Unmarshal([]byte(output), &commentsLarge))
	require.Len(t, commentsLarge.Comments, 6)

	// --- Blockers pagination ---

	// Page 1: limit=3, offset=0
	output, err = runOdinCommand(
		t,
		repoRoot,
		odinBinary,
		runtimeRoot,
		nil,
		"",
		"task", "blockers",
		"--project", "alpha-cli",
		"--task", taskCreate.Key,
		"--limit", "3",
		"--offset", "0",
		"--json",
	)
	require.NoError(t, err, "task blockers page 1 failed: %s", output)

	var blockersPage1 struct {
		TaskKey  string `json:"task_key"`
		Blockers []struct {
			ID      int64  `json:"id"`
			Summary string `json:"summary"`
		} `json:"blockers"`
	}
	require.NoError(t, json.Unmarshal([]byte(output), &blockersPage1))
	require.Len(t, blockersPage1.Blockers, 3)
	require.Equal(t, taskCreate.Key, blockersPage1.TaskKey)
	require.True(t, strings.Contains(blockersPage1.Blockers[0].Summary, "blocker number"))

	// Page 2: limit=3, offset=3
	output, err = runOdinCommand(
		t,
		repoRoot,
		odinBinary,
		runtimeRoot,
		nil,
		"",
		"task", "blockers",
		"--project", "alpha-cli",
		"--task", taskCreate.Key,
		"--limit", "3",
		"--offset", "3",
		"--json",
	)
	require.NoError(t, err, "task blockers page 2 failed: %s", output)

	var blockersPage2 struct {
		TaskKey  string `json:"task_key"`
		Blockers []struct {
			ID      int64  `json:"id"`
			Summary string `json:"summary"`
		} `json:"blockers"`
	}
	require.NoError(t, json.Unmarshal([]byte(output), &blockersPage2))
	require.Len(t, blockersPage2.Blockers, 3)
	require.Equal(t, taskCreate.Key, blockersPage2.TaskKey)

	// Ensure pages are disjoint.
	page1BlockerIDs := make(map[int64]bool)
	for _, b := range blockersPage1.Blockers {
		page1BlockerIDs[b.ID] = true
	}
	for _, b := range blockersPage2.Blockers {
		require.False(t, page1BlockerIDs[b.ID], "blocker ID %d appeared in both pages", b.ID)
	}

	// Limit clamping for blockers.
	output, err = runOdinCommand(
		t,
		repoRoot,
		odinBinary,
		runtimeRoot,
		nil,
		"",
		"task", "blockers",
		"--project", "alpha-cli",
		"--task", taskCreate.Key,
		"--limit", "1000",
		"--offset", "0",
		"--json",
	)
	require.NoError(t, err, "task blockers large limit failed: %s", output)

	var blockersLarge struct {
		Blockers []struct {
			ID int64 `json:"id"`
		} `json:"blockers"`
	}
	require.NoError(t, json.Unmarshal([]byte(output), &blockersLarge))
	require.Len(t, blockersLarge.Blockers, 6)
}
