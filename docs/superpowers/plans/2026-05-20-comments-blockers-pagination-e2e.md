# Comments/Blockers Pagination & E2E Proof Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use `superpowers:subagent-driven-development` for task-by-task execution or `superpowers:executing-plans` for inline execution. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add pagination to `odin task comments/blockers` and add an E2E test that exercises the full CLI flow.

**Source of Truth:** `docs/superpowers/specs/2026-05-20-comments-blockers-pagination-e2e-design.md`

**Architecture:** Additive changes to existing store params, services, CLI parsers, and a new E2E test file.

**Tech Stack:** Go 1.25, SQLite, `charmbracelet/lipgloss`.

**Verification Strategy:** Store tests, service tests, CLI parser tests, E2E test, full `make test`.

**Approval Source:** User-approved design on 2026-05-20.

---

## File Map

- **Modify:** `internal/store/sqlite/models.go`
  - Current: `ListTaskCommentsParams`, `ListTaskBlockersParams` without pagination
  - Planned: Add `Limit` and `Offset` fields

- **Modify:** `internal/store/sqlite/store.go`
  - Current: `ListTaskComments`, `ListTaskBlockers` return all rows
  - Planned: Add `LIMIT ? OFFSET ?` to queries, default limit=50

- **Modify:** `internal/core/comments/service.go`
  - Current: `ListComments(ctx, taskID)`
  - Planned: `ListComments(ctx, taskID, limit, offset)` with defaults

- **Modify:** `internal/core/blockers/service.go`
  - Current: `ListBlockers(ctx, taskID)`
  - Planned: `ListBlockers(ctx, taskID, limit, offset)` with defaults

- **Modify:** `internal/cli/commands/task.go`
  - Current: `TaskCommand` without limit/offset; `comments`/`blockers` subcommands
  - Planned: Add `Limit`, `Offset` fields and arg parsing

- **Modify:** `internal/app/lifecycle/run.go`
  - Current: `task comments/blockers` cases call services without pagination
  - Planned: Thread limit/offset through to services

- **Create:** `internal/e2e/agents_as_teammates_test.go`
  - Responsibility: E2E test covering companion creation, comment, blocker, overview verification

---

## Task 1: Store Pagination

**Purpose:** Add LIMIT/OFFSET support to comment and blocker list queries.

**Files:**
- Modify: `internal/store/sqlite/models.go`
- Modify: `internal/store/sqlite/store.go`
- Test: `internal/store/sqlite/store_test.go`

**Acceptance Criteria:**
- [ ] `ListTaskCommentsParams` and `ListTaskBlockersParams` have `Limit` and `Offset`
- [ ] SQL queries use `LIMIT ? OFFSET ?`
- [ ] Default limit=50 when Limit=0
- [ ] Tests verify pagination behavior

- [ ] **Step 1: Write failing test**

Add to `store_test.go`:

```go
func TestAgentsAsTeammates_Pagination(t *testing.T) {
    // setup db, workspace, project, task, companion
    // create 55 comments
    // test limit=50 returns 50
    // test offset=50 returns 5
}
```

- [ ] **Step 2: Run narrow test**

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && go test ./internal/store/sqlite/... -run TestAgentsAsTeammates_Pagination -v
```

Expected: FAIL

- [ ] **Step 3: Implement**

Update `models.go`:
```go
type ListTaskCommentsParams struct {
    TaskID int64
    Limit  int
    Offset int
}
type ListTaskBlockersParams struct {
    TaskID int64
    Limit  int
    Offset int
}
```

Update `store.go` `ListTaskComments`:
```go
limit := params.Limit
if limit <= 0 {
    limit = 50
}
if limit > 500 {
    limit = 500
}
offset := params.Offset
if offset < 0 {
    offset = 0
}
rows, err := store.db.QueryContext(ctx,
    `SELECT id, task_id, author_companion_id, body, created_at FROM task_comments WHERE task_id = ? ORDER BY created_at ASC, id ASC LIMIT ? OFFSET ?`,
    params.TaskID, limit, offset)
```

Do the same for `ListTaskBlockers`.

- [ ] **Step 4: Run narrow test**

Expected: PASS

- [ ] **Step 5: Run broader checks**

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && make test
```

Expected: PASS

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && git add internal/store/sqlite/models.go internal/store/sqlite/store.go internal/store/sqlite/store_test.go
cd /home/orchestrator/repos/github/marcusgoll/odin-os && git commit -m "feat: add pagination to comment and blocker store queries"
```

---

## Task 2: Service Pagination

**Purpose:** Thread limit/offset through services.

**Files:**
- Modify: `internal/core/comments/service.go`
- Modify: `internal/core/blockers/service.go`
- Test: `internal/core/comments/service_test.go`
- Test: `internal/core/blockers/service_test.go`

**Acceptance Criteria:**
- [ ] Services accept limit/offset with defaults

- [ ] **Step 1: Write failing test**

Update service tests to call `ListComments(ctx, taskID, 10, 0)` and assert only 10 returned.

- [ ] **Step 2: Run narrow test**

Expected: FAIL

- [ ] **Step 3: Implement**

Update `comments/service.go`:
```go
func (s Service) ListComments(ctx context.Context, taskID int64, limit, offset int) ([]sqlite.TaskComment, error) {
    if s.Store == nil {
        return nil, fmt.Errorf("comment store is required")
    }
    return s.Store.ListTaskComments(ctx, sqlite.ListTaskCommentsParams{
        TaskID: taskID,
        Limit:  limit,
        Offset: offset,
    })
}
```

Same pattern for blockers.

- [ ] **Step 4: Run narrow test**

Expected: PASS

- [ ] **Step 5: Run broader checks**

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && make test
```

Expected: PASS

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && git add internal/core/comments/service.go internal/core/comments/service_test.go internal/core/blockers/service.go internal/core/blockers/service_test.go
cd /home/orchestrator/repos/github/marcusgoll/odin-os && git commit -m "feat: thread pagination through comment and blocker services"
```

---

## Task 3: CLI Pagination

**Purpose:** Wire `--limit` and `--offset` flags to `odin task comments/blockers`.

**Files:**
- Modify: `internal/cli/commands/task.go`
- Modify: `internal/cli/commands/task_test.go`
- Modify: `internal/app/lifecycle/run.go`

**Acceptance Criteria:**
- [ ] `--limit` and `--offset` parse correctly
- [ ] Defaults applied when omitted
- [ ] Values clamped (limit min 1, max 500; offset min 0)

- [ ] **Step 1: Write failing test**

Add to `task_test.go`:
```go
func TestParseTask_CommentsLimitOffset(t *testing.T) {
    cmd, err := ParseTask([]string{"comments", "--project", "odin", "--task", "T-1", "--limit", "25", "--offset", "10"})
    require.NoError(t, err)
    require.Equal(t, 25, cmd.Limit)
    require.Equal(t, 10, cmd.Offset)
}
```

- [ ] **Step 2: Run narrow test**

Expected: FAIL

- [ ] **Step 3: Implement**

Update `TaskCommand`:
```go
type TaskCommand struct {
    // ... existing fields ...
    Limit  int
    Offset int
}
```

Parse `--limit` and `--offset` as integers. Apply defaults/clamping in parser or in `runTask`.

Update `runTask` `comments` and `blockers` cases to pass `command.Limit`, `command.Offset` to services.

- [ ] **Step 4: Run narrow test**

Expected: PASS

- [ ] **Step 5: Run broader checks**

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && make test
```

Expected: PASS

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && git add internal/cli/commands/task.go internal/cli/commands/task_test.go internal/app/lifecycle/run.go
cd /home/orchestrator/repos/github/marcusgoll/odin-os && git commit -m "feat: CLI pagination flags for task comments and blockers"
```

---

## Task 4: E2E Test

**Purpose:** Prove the full CLI flow works end-to-end.

**Files:**
- Create: `internal/e2e/agents_as_teammates_test.go`

**Acceptance Criteria:**
- [ ] Creates companion, task, comment, blocker via CLI
- [ ] Verifies `odin task comments/blockers` output
- [ ] Verifies `odin overview --json` counts
- [ ] Verifies pagination (55 comments, limit=50, offset=50)

- [ ] **Step 1: Write failing test**

Create `internal/e2e/agents_as_teammates_test.go`:

```go
package e2e

import (
    "context"
    "encoding/json"
    "os/exec"
    "path/filepath"
    "strings"
    "testing"

    "github.com/stretchr/testify/require"
    "odin-os/internal/cli/overview"
)

func TestAgentsAsTeammates_EndToEnd(t *testing.T) {
    ctx := context.Background()
    tmpDir := t.TempDir()
    dbPath := filepath.Join(tmpDir, "odin.db")

    // Bootstrap workspace and project via store or odin commands
    // ... use existing e2e helpers if available ...

    // Create companion
    cmd := exec.CommandContext(ctx, "go", "run", "./cmd/odin", "companion", "create",
        "--key", "e2e-agent", "--title", "E2E Agent", "--display-name", "E2E", "--icon", "🧪")
    cmd.Dir = projectRoot(t)
    require.NoError(t, cmd.Run())

    // Create task (via work start or task create)
    // ...

    // Post comment
    cmd = exec.CommandContext(ctx, "go", "run", "./cmd/odin", "companion", "comment",
        "--project", "odin", "--task", "E2E-1", "--text", "Hello from e2e")
    cmd.Dir = projectRoot(t)
    out, err := cmd.CombinedOutput()
    require.NoError(t, err, string(out))

    // Surface blocker
    cmd = exec.CommandContext(ctx, "go", "run", "./cmd/odin", "companion", "block",
        "--project", "odin", "--task", "E2E-1", "--summary", "E2E blocker")
    cmd.Dir = projectRoot(t)
    out, err = cmd.CombinedOutput()
    require.NoError(t, err, string(out))

    // Verify task comments
    cmd = exec.CommandContext(ctx, "go", "run", "./cmd/odin", "task", "comments",
        "--project", "odin", "--task", "E2E-1", "--json")
    cmd.Dir = projectRoot(t)
    out, err = cmd.Output()
    require.NoError(t, err)
    require.Contains(t, string(out), "Hello from e2e")

    // Verify overview counts
    cmd = exec.CommandContext(ctx, "go", "run", "./cmd/odin", "overview", "--json")
    cmd.Dir = projectRoot(t)
    out, err = cmd.Output()
    require.NoError(t, err)
    var view overview.View
    require.NoError(t, json.Unmarshal(out, &view))
    // find work item and assert counts
}
```

- [ ] **Step 2: Run narrow test**

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && go test ./internal/e2e/... -run TestAgentsAsTeammates_EndToEnd -v
```

Expected: FAIL (file doesn't exist yet)

- [ ] **Step 3: Implement**

Write the test file using existing e2e patterns in `internal/e2e/`. Look at how other e2e tests bootstrap the workspace and run `odin` commands.

- [ ] **Step 4: Run narrow test**

Expected: PASS

- [ ] **Step 5: Run broader checks**

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && make test
```

Expected: PASS

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && git add internal/e2e/agents_as_teammates_test.go
cd /home/orchestrator/repos/github/marcusgoll/odin-os && git commit -m "test: e2e proof for agents as teammates CLI flow"
```

---

## Task 5: Final Verification

**Purpose:** Confirm the slice is green.

- [ ] **Step 1:** `make test` passes
- [ ] **Step 2:** `make lint` passes
- [ ] **Step 3:** `make fmtcheck` passes
- [ ] **Step 4:** Commit any fixes

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && make test && make lint && make fmtcheck
```

---

## Rollout Notes

- No migration required.
- Default limit of 50 is backward-compatible (previous behavior was unlimited).
