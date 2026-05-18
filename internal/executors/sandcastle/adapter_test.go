package sandcastle

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"odin-os/internal/executors/contract"
)

func TestSandcastleRunTaskFailsWhenIsolationRequiredWithoutWorktreePath(t *testing.T) {
	t.Setenv("ODIN_SANDCASTLE_DRIVER", writeSandcastleTraceDriver(t, filepath.Join(t.TempDir(), "trace.json")))

	_, err := NewHeadless().RunTask(context.Background(), contract.TaskSpec{
		ID:     "runtime-smoke",
		Kind:   contract.TaskKindGeneral,
		Scope:  "project",
		Prompt: "say ready",
		Metadata: map[string]string{
			"requires_isolated_worktree": "true",
			"repo_root":                  t.TempDir(),
			"sandbox_mode":               "workspace-write",
			"production_access":          "none",
		},
	})
	if err == nil || !strings.Contains(err.Error(), "isolated worktree required") {
		t.Fatalf("RunTask() error = %v, want isolated worktree required", err)
	}
}

func TestSandcastleRunTaskFailsWhenIsolationRequiredUsesRepoRootAsWorktree(t *testing.T) {
	tracePath := filepath.Join(t.TempDir(), "trace.json")
	t.Setenv("ODIN_SANDCASTLE_DRIVER", writeSandcastleTraceDriver(t, tracePath))
	repoRoot := t.TempDir()

	_, err := NewHeadless().RunTask(context.Background(), contract.TaskSpec{
		ID:     "runtime-smoke",
		Kind:   contract.TaskKindGeneral,
		Scope:  "project",
		Prompt: "say ready",
		Metadata: map[string]string{
			"requires_isolated_worktree": "true",
			"repo_root":                  repoRoot,
			"worktree_path":              repoRoot,
			"sandbox_mode":               "workspace-write",
			"production_access":          "none",
		},
	})
	if err == nil || !strings.Contains(err.Error(), "isolated worktree required") {
		t.Fatalf("RunTask() error = %v, want isolated worktree required", err)
	}
	if _, statErr := os.Stat(tracePath); !os.IsNotExist(statErr) {
		t.Fatalf("driver trace stat error = %v, want driver not invoked", statErr)
	}
}

func TestSandcastleRunTaskFailsWhenIsolationRequiredUsesSymlinkToRepoRootAsWorktree(t *testing.T) {
	tracePath := filepath.Join(t.TempDir(), "trace.json")
	t.Setenv("ODIN_SANDCASTLE_DRIVER", writeSandcastleTraceDriver(t, tracePath))
	repoRoot := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repoRoot, 0o755); err != nil {
		t.Fatalf("MkdirAll(repo) error = %v", err)
	}
	worktreePath := filepath.Join(t.TempDir(), "repo-link")
	if err := os.Symlink(repoRoot, worktreePath); err != nil {
		t.Fatalf("Symlink(repo) error = %v", err)
	}

	_, err := NewHeadless().RunTask(context.Background(), contract.TaskSpec{
		ID:     "runtime-smoke",
		Kind:   contract.TaskKindGeneral,
		Scope:  "project",
		Prompt: "say ready",
		Metadata: map[string]string{
			"requires_isolated_worktree": "true",
			"repo_root":                  repoRoot,
			"worktree_path":              worktreePath,
			"sandbox_mode":               "workspace-write",
			"production_access":          "none",
		},
	})
	if err == nil || !strings.Contains(err.Error(), "isolated worktree required") {
		t.Fatalf("RunTask() error = %v, want isolated worktree required", err)
	}
	if _, statErr := os.Stat(tracePath); !os.IsNotExist(statErr) {
		t.Fatalf("driver trace stat error = %v, want driver not invoked", statErr)
	}
}

func TestSandcastleRunTaskFailsOnDangerFullAccessSandboxMode(t *testing.T) {
	tracePath := filepath.Join(t.TempDir(), "trace.json")
	t.Setenv("ODIN_SANDCASTLE_DRIVER", writeSandcastleTraceDriver(t, tracePath))

	_, err := NewHeadless().RunTask(context.Background(), contract.TaskSpec{
		ID:     "runtime-smoke",
		Kind:   contract.TaskKindGeneral,
		Scope:  "project",
		Prompt: "say ready",
		Metadata: map[string]string{
			"sandbox_mode": "danger-full-access",
		},
	})
	if err == nil || !strings.Contains(err.Error(), "danger-full-access") {
		t.Fatalf("RunTask() error = %v, want danger-full-access rejection", err)
	}
	if _, statErr := os.Stat(tracePath); !os.IsNotExist(statErr) {
		t.Fatalf("driver trace stat error = %v, want driver not invoked", statErr)
	}
}

func TestSandcastleRunTaskFailsOnProductionAccess(t *testing.T) {
	tracePath := filepath.Join(t.TempDir(), "trace.json")
	t.Setenv("ODIN_SANDCASTLE_DRIVER", writeSandcastleTraceDriver(t, tracePath))

	_, err := NewHeadless().RunTask(context.Background(), contract.TaskSpec{
		ID:     "runtime-smoke",
		Kind:   contract.TaskKindGeneral,
		Scope:  "project",
		Prompt: "say ready",
		Metadata: map[string]string{
			"production_access": "write",
		},
	})
	if err == nil || !strings.Contains(err.Error(), "production access") {
		t.Fatalf("RunTask() error = %v, want production access rejection", err)
	}
	if _, statErr := os.Stat(tracePath); !os.IsNotExist(statErr) {
		t.Fatalf("driver trace stat error = %v, want driver not invoked", statErr)
	}
}

func TestSandcastleRunTaskUsesLeasedWorktree(t *testing.T) {
	tracePath := filepath.Join(t.TempDir(), "trace.json")
	t.Setenv("ODIN_SANDCASTLE_DRIVER", writeSandcastleTraceDriver(t, tracePath))
	repoRoot, worktreePath := createSandcastleRepoAndWorktree(t)

	result, err := NewHeadless().RunTask(context.Background(), contract.TaskSpec{
		ID:     "runtime-smoke",
		Kind:   contract.TaskKindGeneral,
		Scope:  "project",
		Prompt: "say ready",
		Metadata: map[string]string{
			"requires_isolated_worktree": "true",
			"repo_root":                  repoRoot,
			"worktree_path":              worktreePath,
			"branch_name":                "worker/runtime-smoke",
			"sandbox_mode":               "workspace-write",
			"production_access":          "none",
		},
	})
	if err != nil {
		t.Fatalf("RunTask() error = %v", err)
	}
	if result.Status != "completed" {
		t.Fatalf("Status = %q, want completed", result.Status)
	}

	trace, err := os.ReadFile(tracePath)
	if err != nil {
		t.Fatalf("ReadFile(trace) error = %v", err)
	}
	var payload struct {
		CWD string `json:"cwd"`
	}
	if err := json.Unmarshal(trace, &payload); err != nil {
		t.Fatalf("Unmarshal(trace) error = %v", err)
	}
	if filepath.Clean(payload.CWD) != filepath.Clean(worktreePath) {
		t.Fatalf("driver cwd = %q, want worktree %q", payload.CWD, worktreePath)
	}
}

func writeSandcastleTraceDriver(t *testing.T, tracePath string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "sandcastle-trace-driver.sh")
	script := `#!/usr/bin/env bash
set -euo pipefail
cat >/dev/null
python3 - ` + shellQuote(tracePath) + ` <<'PY'
import json
import os
import sys

trace_path = sys.argv[1]
with open(trace_path, "w", encoding="utf-8") as handle:
    json.dump({"cwd": os.getcwd()}, handle)
print(json.dumps({"status": "completed", "output": "sandcastle ready", "metadata": {"driver": "trace"}}))
PY
`
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("WriteFile(driver) error = %v", err)
	}
	return path
}

func createSandcastleRepoAndWorktree(t *testing.T) (string, string) {
	t.Helper()

	root := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("MkdirAll(repo) error = %v", err)
	}
	runGit(t, root, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("fixture\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(readme) error = %v", err)
	}
	runGit(t, root, "add", "README.md")
	runGit(t, root, "-c", "user.name=Odin Test", "-c", "user.email=odin@example.test", "commit", "-m", "fixture")
	worktreePath := filepath.Join(t.TempDir(), "worktree")
	runGit(t, root, "worktree", "add", "-b", "worker/runtime-smoke", worktreePath)
	return root, worktreePath
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()

	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, output)
	}
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}
