package commands

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseTaskCreate(t *testing.T) {
	t.Parallel()

	command, err := ParseTask([]string{"create", "--project", "alpha", "--title", "cutover smoke"})
	if err != nil {
		t.Fatalf("ParseTask() error = %v", err)
	}
	if command.Name != "create" {
		t.Fatalf("Name = %q, want create", command.Name)
	}
	if command.ProjectKey != "alpha" {
		t.Fatalf("ProjectKey = %q, want alpha", command.ProjectKey)
	}
	if command.Title != "cutover smoke" {
		t.Fatalf("Title = %q, want cutover smoke", command.Title)
	}
	if command.JSON {
		t.Fatalf("JSON = true, want false")
	}
}

func TestParseTaskRunJSON(t *testing.T) {
	t.Parallel()

	command, err := ParseTask([]string{
		"run",
		"--project", "alpha",
		"--title", "run from cli",
		"--acceptance", "fixture driver completes",
		"--acceptance-criteria", "run is recorded",
		"--json",
	})
	if err != nil {
		t.Fatalf("ParseTask() error = %v", err)
	}
	if command.Name != "run" {
		t.Fatalf("Name = %q, want run", command.Name)
	}
	if !command.JSON {
		t.Fatalf("JSON = false, want true")
	}
	if len(command.AcceptanceCriteria) != 2 || command.AcceptanceCriteria[0] != "fixture driver completes" || command.AcceptanceCriteria[1] != "run is recorded" {
		t.Fatalf("AcceptanceCriteria = %#v", command.AcceptanceCriteria)
	}
}

func TestParseTaskRejectsMissingTitle(t *testing.T) {
	t.Parallel()

	if _, err := ParseTask([]string{"create", "--project", "alpha"}); err == nil {
		t.Fatal("ParseTask() error = nil, want missing title error")
	}
}

func TestParseTask_Comments(t *testing.T) {
	cmd, err := ParseTask([]string{"comments", "--project", "odin", "--task", "ODN-123"})
	require.NoError(t, err)
	require.Equal(t, "comments", cmd.Name)
	require.Equal(t, "odin", cmd.ProjectKey)
	require.Equal(t, "ODN-123", cmd.TaskKey)
}

func TestParseTask_Blockers(t *testing.T) {
	cmd, err := ParseTask([]string{"blockers", "--project", "odin", "--task", "ODN-123"})
	require.NoError(t, err)
	require.Equal(t, "blockers", cmd.Name)
	require.Equal(t, "odin", cmd.ProjectKey)
	require.Equal(t, "ODN-123", cmd.TaskKey)
}

func TestParseTask_CommentsWithPagination(t *testing.T) {
	cmd, err := ParseTask([]string{"comments", "--project", "odin", "--task", "ODN-123", "--limit", "10", "--offset", "5"})
	require.NoError(t, err)
	require.Equal(t, 10, cmd.Limit)
	require.Equal(t, 5, cmd.Offset)
}

func TestParseTask_BlockersWithPagination(t *testing.T) {
	cmd, err := ParseTask([]string{"blockers", "--project", "odin", "--task", "ODN-123", "--limit", "25", "--offset", "0"})
	require.NoError(t, err)
	require.Equal(t, 25, cmd.Limit)
	require.Equal(t, 0, cmd.Offset)
}

func TestParseTask_RejectsNegativeLimit(t *testing.T) {
	_, err := ParseTask([]string{"comments", "--project", "odin", "--task", "ODN-123", "--limit", "-1"})
	require.Error(t, err)
}

func TestParseTask_RejectsNegativeOffset(t *testing.T) {
	_, err := ParseTask([]string{"blockers", "--project", "odin", "--task", "ODN-123", "--offset", "-1"})
	require.Error(t, err)
}
