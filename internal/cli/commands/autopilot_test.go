package commands

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"odin-os/internal/store/sqlite"
)

func setupAutopilotTestStore(t *testing.T) *sqlite.Store {
	t.Helper()
	store, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := store.Migrate(context.Background()); err != nil {
		t.Fatalf("migrate store: %v", err)
	}
	ctx := context.Background()
	if _, err := store.CreateProject(ctx, sqlite.CreateProjectParams{
		Key:     "odin-core",
		Name:    "Odin Core",
		GitRoot: "/tmp/odin-core",
	}); err != nil {
		t.Fatalf("create project: %v", err)
	}
	return store
}

func TestParseAutopilotStartRequiresProjectAndObjective(t *testing.T) {
	t.Parallel()
	_, err := ParseAutopilot([]string{"start", "--project", "odin-core"})
	if err == nil || !strings.Contains(err.Error(), "--objective is required") {
		t.Fatalf("expected objective required error, got: %v", err)
	}
	_, err = ParseAutopilot([]string{"start", "--objective", "build something"})
	if err == nil || !strings.Contains(err.Error(), "--project is required") {
		t.Fatalf("expected project required error, got: %v", err)
	}
}

func TestParseAutopilotStatusRequiresGoal(t *testing.T) {
	t.Parallel()
	_, err := ParseAutopilot([]string{"status"})
	if err == nil || !strings.Contains(err.Error(), "--goal is required") {
		t.Fatalf("expected goal required error, got: %v", err)
	}
}

func TestRunAutopilotStartCreatesGoal(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := setupAutopilotTestStore(t)
	defer store.Close()

	var stdout bytes.Buffer
	err := RunAutopilot(ctx, store, []string{"start", "--project", "odin-core", "--objective", "Build autonomous worker shim"}, &stdout)
	if err != nil {
		t.Fatalf("run autopilot start: %v", err)
	}
	out := stdout.String()
	if !strings.Contains(out, "status=queued") {
		t.Fatalf("expected queued status in output, got: %s", out)
	}
	if !strings.Contains(out, "objective=\"Build autonomous worker shim\"") {
		t.Fatalf("expected objective in output, got: %s", out)
	}
}

func TestRunAutopilotStatusShowsGoal(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := setupAutopilotTestStore(t)
	defer store.Close()

	var stdout bytes.Buffer
	err := RunAutopilot(ctx, store, []string{"start", "--project", "odin-core", "--objective", "Build autonomous worker shim"}, &stdout)
	if err != nil {
		t.Fatalf("run autopilot start: %v", err)
	}

	out := stdout.String()
	parts := strings.SplitN(out, " ", 2)
	keyPart := strings.TrimPrefix(parts[0], "goal=")
	key := strings.TrimSpace(keyPart)

	stdout.Reset()
	err = RunAutopilot(ctx, store, []string{"status", "--goal", key}, &stdout)
	if err != nil {
		t.Fatalf("run autopilot status: %v", err)
	}
	out = stdout.String()
	if !strings.Contains(out, "status=queued") {
		t.Fatalf("expected queued status in status output, got: %s", out)
	}
}

func TestRunAutopilotStartJSONOutput(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := setupAutopilotTestStore(t)
	defer store.Close()

	var stdout bytes.Buffer
	err := RunAutopilot(ctx, store, []string{"start", "--project", "odin-core", "--objective", "Test JSON", "--json"}, &stdout)
	if err != nil {
		t.Fatalf("run autopilot start --json: %v", err)
	}
	out := stdout.String()
	if !strings.Contains(out, `"status": "queued"`) {
		t.Fatalf("expected JSON queued status, got: %s", out)
	}
	if !strings.Contains(out, `"objective": "Test JSON"`) {
		t.Fatalf("expected JSON objective, got: %s", out)
	}
}

func TestRunAutopilotPauseResume(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := setupAutopilotTestStore(t)
	defer store.Close()

	var stdout bytes.Buffer
	err := RunAutopilot(ctx, store, []string{"start", "--project", "odin-core", "--objective", "Pause resume test"}, &stdout)
	if err != nil {
		t.Fatalf("run autopilot start: %v", err)
	}
	out := stdout.String()
	parts := strings.SplitN(out, " ", 2)
	keyPart := strings.TrimPrefix(parts[0], "goal=")
	key := strings.TrimSpace(keyPart)

	stdout.Reset()
	err = RunAutopilot(ctx, store, []string{"pause", "--goal", key}, &stdout)
	if err != nil {
		t.Fatalf("run autopilot pause: %v", err)
	}
	if !strings.Contains(stdout.String(), "autopilot paused") {
		t.Fatalf("expected pause confirmation, got: %s", stdout.String())
	}

	stdout.Reset()
	err = RunAutopilot(ctx, store, []string{"resume", "--goal", key}, &stdout)
	if err != nil {
		t.Fatalf("run autopilot resume: %v", err)
	}
	if !strings.Contains(stdout.String(), "autopilot resumed") {
		t.Fatalf("expected resume confirmation, got: %s", stdout.String())
	}
}

func TestRunAutopilotStatusMissingGoal(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := setupAutopilotTestStore(t)
	defer store.Close()

	var stdout bytes.Buffer
	err := RunAutopilot(ctx, store, []string{"status", "--goal", "nonexistent"}, &stdout)
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected not found error, got: %v", err)
	}
}
