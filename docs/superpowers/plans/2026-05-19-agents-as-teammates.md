# Agents as Teammates Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use `superpowers:subagent-driven-development` for task-by-task execution or `superpowers:executing-plans` for inline execution. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add companion identity metadata, task comment threads with `@mentions`, and advisory task blockers to `odin-os`, surfaced in the CLI and TUI without changing the work-primary hierarchy.

**Source of Truth:** `docs/superpowers/specs/2026-05-19-agents-as-teammates-design.md`

**Architecture:** Extend the monolithic SQLite store with three new tables (`task_comments`, `task_comment_mentions`, `task_blockers`) and additive companion columns. Wrap new store methods in thin `comments.Service` and `blockers.Service` structs. Wire new CLI subcommands through the existing parser + `run.go` switch pattern. Enrich `overview.View` via new projection queries and render the data as additive TUI columns.

**Tech Stack:** Go 1.25, SQLite (`modernc.org/sqlite`), `charmbracelet/lipgloss`, `charmbracelet/table`.

**Verification Strategy:** Store-level CRUD tests, mention parser unit tests, service integration tests against real SQLite, CLI parser unit tests, TUI snapshot tests, and full-suite `make test`.

**Approval Source:** User-approved design (Approach B) on 2026-05-19. Routine planning gates satisfied under active instruction to continue.

---

## File Map

- **Create:** `internal/store/sqlite/migrations/0053_agents_as_teammates.sql`
  - Responsibility: Additive schema migration for companion identity columns and comment/blocker tables.
  - Used by: Migration runner (`migrations.go`), store tests.

- **Modify:** `internal/store/sqlite/models.go`
  - Current responsibility: Hand-written Go structs for all SQLite entities.
  - Planned change: Add `DisplayName`, `Icon`, `Color` to `Companion`; add `TaskComment`, `TaskCommentMention`, `TaskBlocker`, and their `*Params` / `*ListParams` structs.

- **Modify:** `internal/store/sqlite/store.go`
  - Current responsibility: Monolithic `*Store` with all CRUD methods.
  - Planned change: Add `CreateTaskComment`, `ListTaskComments`, `CreateTaskBlocker`, `ResolveTaskBlocker`, `ListTaskBlockers`, `UpdateCompanionDisplay` methods.

- **Create:** `internal/core/comments/mentions.go`
  - Responsibility: Pure function for extracting `@CompanionKey` mention tokens from comment body text.
  - Used by: `comments.Service`, CLI wiring, runtime comment emission.

- **Create:** `internal/core/comments/mentions_test.go`
  - Covers: Multiple mentions, self-mention, mention inside code fences, non-existent keys, empty body.

- **Create:** `internal/core/comments/service.go`
  - Responsibility: `comments.Service` wrapping store methods; validates task existence, parses mentions, persists comments and mention indices.
  - Used by: CLI wiring (`run.go`), runtime comment emission.

- **Create:** `internal/core/blockers/service.go`
  - Responsibility: `blockers.Service` wrapping store methods; validates task existence, persists blockers, resolves blockers.
  - Used by: CLI wiring (`run.go`), runtime blocker emission.

- **Modify:** `internal/cli/commands/companion.go`
  - Current responsibility: Parses `odin companion <subcommand>` args.
  - Planned change: Add `comment`, `block`, `resolve-block` subcommand parsing; add `TaskKey`, `Text`, `Summary`, `Details`, `BlockerID` fields to `CompanionCommand`; add `CommentView`, `BlockerView` structs.

- **Modify:** `internal/cli/commands/task.go`
  - Current responsibility: Parses `odin task <create|run>` args.
  - Planned change: Add `comments` and `blockers` subcommand parsing; add `TaskCommentsView`, `TaskBlockersView` structs.

- **Modify:** `internal/app/lifecycle/run.go`
  - Current responsibility: CLI command routing and service instantiation.
  - Planned change: Wire `companion comment`, `companion block`, `companion resolve-block`, `task comments`, `task blockers` to their respective services and render JSON/human output.

- **Modify:** `internal/runtime/projections/projections.go`
  - Current responsibility: Read-side SQL projections for the overview builder.
  - Planned change: Add `ListTaskCommentCounts` and `ListTaskBlockerCounts` projection functions.

- **Modify:** `internal/cli/overview/service.go`
  - Current responsibility: Assembles `overview.View` from store + projections.
  - Planned change: Add `CommentCount`, `OpenBlockerCount`, `CompanionDisplay` to `WorkItemSummary`; add `DisplayName`, `Icon`, `Color` to `CompanionSummary`; populate all new fields in `Build`.

- **Modify:** `internal/cli/tui/sections.go`
  - Current responsibility: Renders TUI dashboard sections.
  - Planned change: Update `renderWorkItems` companion column to `icon display_name`, add `Comments` and `Blockers` columns with count badges.

- **Modify:** `internal/cli/tui/theme.go`
  - Current responsibility: Lipgloss styles and color palette.
  - Planned change: Add `blockerBadgeStyle` (attention/red) if not already present.

- **Test:** `internal/store/sqlite/store_test.go`
  - Covers: Migration round-trip, CRUD for comments/blockers, companion display update.

- **Test:** `internal/core/comments/mentions_test.go`
  - Covers: Mention parser edge cases.

- **Test:** `internal/cli/commands/companion_test.go`, `task_test.go`
  - Covers: New subcommand parsing and validation.

---

## Task 1: Migration, Models, and Store CRUD

**Purpose:** Lay the data foundation. All later tasks depend on this.

**Files:**
- Create: `internal/store/sqlite/migrations/0053_agents_as_teammates.sql`
- Modify: `internal/store/sqlite/models.go`
- Modify: `internal/store/sqlite/store.go`
- Test: `internal/store/sqlite/store_test.go`

**Acceptance Criteria:**
- [ ] Migration applies cleanly to a fresh DB and an existing migrated DB.
- [ ] New store methods compile and pass CRUD tests.
- [ ] No regression in existing store tests.

- [ ] **Step 1: Write the failing test**

Add to `internal/store/sqlite/store_test.go`:

```go
func TestAgentsAsTeammates_CRUD(t *testing.T) {
    dbPath := filepath.Join(t.TempDir(), "odin.db")
    store, err := Open(dbPath)
    require.NoError(t, err)
    require.NoError(t, store.Migrate(context.Background()))

    // Create a workspace, project, companion, and task
    // ... setup helpers ...

    // Test companion display update
    companion, err := store.UpdateCompanionDisplay(ctx, UpdateCompanionDisplayParams{
        ID:          companionID,
        DisplayName: "Marcus",
        Icon:        "🦉",
        Color:       "#c084fc",
    })
    require.NoError(t, err)
    require.Equal(t, "Marcus", companion.DisplayName)

    // Test comment creation
    comment, err := store.CreateTaskComment(ctx, CreateTaskCommentParams{
        TaskID:            taskID,
        AuthorCompanionID: &companionID,
        Body:              "Checking in on this @test-agent",
    })
    require.NoError(t, err)
    require.NotZero(t, comment.ID)

    // Test comment listing
    comments, err := store.ListTaskComments(ctx, ListTaskCommentsParams{TaskID: taskID})
    require.NoError(t, err)
    require.Len(t, comments, 1)

    // Test mention indexing
    mentions, err := store.ListTaskCommentMentions(ctx, ListTaskCommentMentionsParams{CommentID: comment.ID})
    require.NoError(t, err)
    require.Len(t, mentions, 0) // no indexed mentions in this test

    // Test blocker creation
    blocker, err := store.CreateTaskBlocker(ctx, CreateTaskBlockerParams{
        TaskID:            taskID,
        AuthorCompanionID: &companionID,
        Summary:           "Missing API key",
        Details:           "The OpenRouter key is not set in environment.",
    })
    require.NoError(t, err)
    require.Equal(t, "open", blocker.Status)

    // Test blocker resolution
    resolved, err := store.ResolveTaskBlocker(ctx, ResolveTaskBlockerParams{
        ID:                     blocker.ID,
        ResolvedByCompanionID:  &companionID,
    })
    require.NoError(t, err)
    require.Equal(t, "resolved", resolved.Status)
    require.NotNil(t, resolved.ResolvedAt)
}
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/store/sqlite/... -run TestAgentsAsTeammates_CRUD -v
```

Expected:

```text
FAIL: undefined: UpdateCompanionDisplayParams, CreateTaskCommentParams, etc.
```

- [ ] **Step 3: Implement the minimal change**

Create `internal/store/sqlite/migrations/0053_agents_as_teammates.sql`:

```sql
-- Agents as Teammates: companion identity and task collaboration tables

ALTER TABLE companions ADD COLUMN display_name TEXT;
ALTER TABLE companions ADD COLUMN icon TEXT DEFAULT '🤖';
ALTER TABLE companions ADD COLUMN color TEXT DEFAULT 'white';

CREATE TABLE IF NOT EXISTS task_comments (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  task_id INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  author_companion_id INTEGER REFERENCES companions(id) ON DELETE SET NULL,
  body TEXT NOT NULL,
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_task_comments_task_id ON task_comments(task_id);

CREATE TABLE IF NOT EXISTS task_comment_mentions (
  comment_id INTEGER NOT NULL REFERENCES task_comments(id) ON DELETE CASCADE,
  mentioned_companion_id INTEGER NOT NULL REFERENCES companions(id) ON DELETE CASCADE,
  PRIMARY KEY (comment_id, mentioned_companion_id)
);

CREATE TABLE IF NOT EXISTS task_blockers (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  task_id INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  author_companion_id INTEGER REFERENCES companions(id) ON DELETE SET NULL,
  summary TEXT NOT NULL,
  details TEXT,
  status TEXT CHECK(status IN ('open','resolved')) DEFAULT 'open',
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
  resolved_at DATETIME,
  resolved_by_companion_id INTEGER REFERENCES companions(id) ON DELETE SET NULL
);

CREATE INDEX IF NOT EXISTS idx_task_blockers_task_id ON task_blockers(task_id);
```

Update `internal/store/sqlite/models.go`:

```go
type Companion struct {
    // ... existing fields ...
    DisplayName string
    Icon        string
    Color       string
}

type UpdateCompanionDisplayParams struct {
    ID          int64
    DisplayName string
    Icon        string
    Color       string
}

type TaskComment struct {
    ID                int64
    TaskID            int64
    AuthorCompanionID *int64
    Body              string
    CreatedAt         time.Time
}

type CreateTaskCommentParams struct {
    TaskID            int64
    AuthorCompanionID *int64
    Body              string
}

type ListTaskCommentsParams struct {
    TaskID int64
}

type TaskCommentMention struct {
    CommentID           int64
    MentionedCompanionID int64
}

type TaskBlocker struct {
    ID                   int64
    TaskID               int64
    AuthorCompanionID    *int64
    Summary              string
    Details              string
    Status               string
    CreatedAt            time.Time
    ResolvedAt           *time.Time
    ResolvedByCompanionID *int64
}

type CreateTaskBlockerParams struct {
    TaskID            int64
    AuthorCompanionID *int64
    Summary           string
    Details           string
}

type ResolveTaskBlockerParams struct {
    ID                    int64
    ResolvedByCompanionID *int64
}

type ListTaskBlockersParams struct {
    TaskID int64
}
```

Add store methods to `internal/store/sqlite/store.go`:

```go
func (store *Store) UpdateCompanionDisplay(ctx context.Context, params UpdateCompanionDisplayParams) (Companion, error) { /* ... */ }
func (store *Store) CreateTaskComment(ctx context.Context, params CreateTaskCommentParams) (TaskComment, error) { /* ... */ }
func (store *Store) ListTaskComments(ctx context.Context, params ListTaskCommentsParams) ([]TaskComment, error) { /* ... */ }
func (store *Store) CreateTaskCommentMention(ctx context.Context, params CreateTaskCommentMentionParams) (TaskCommentMention, error) { /* ... */ }
func (store *Store) ListTaskCommentMentions(ctx context.Context, params ListTaskCommentMentionsParams) ([]TaskCommentMention, error) { /* ... */ }
func (store *Store) CreateTaskBlocker(ctx context.Context, params CreateTaskBlockerParams) (TaskBlocker, error) { /* ... */ }
func (store *Store) ResolveTaskBlocker(ctx context.Context, params ResolveTaskBlockerParams) (TaskBlocker, error) { /* ... */ }
func (store *Store) ListTaskBlockers(ctx context.Context, params ListTaskBlockersParams) ([]TaskBlocker, error) { /* ... */ }
```

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/store/sqlite/... -run TestAgentsAsTeammates_CRUD -v
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os && make test
```

Expected:

```text
PASS (no regressions in existing store tests)
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/odin-os && git add internal/store/sqlite/migrations/0053_agents_as_teammates.sql internal/store/sqlite/models.go internal/store/sqlite/store.go internal/store/sqlite/store_test.go
cd /home/orchestrator/odin-os && git commit -m "feat: migration, models, and store CRUD for agent comments and blockers"
```

---

## Task 2: Mention Parser

**Purpose:** Extract `@CompanionKey` tokens from comment bodies so mentions can be indexed and notifications can be built later.

**Files:**
- Create: `internal/core/comments/mentions.go`
- Create: `internal/core/comments/mentions_test.go`

**Acceptance Criteria:**
- [ ] Parses multiple mentions.
- [ ] Ignores mentions inside inline code backticks and code fences.
- [ ] Returns deduplicated keys.
- [ ] Empty body returns empty slice.

- [ ] **Step 1: Write the failing test**

Create `internal/core/comments/mentions_test.go`:

```go
package comments

import (
    "testing"
    "github.com/stretchr/testify/require"
)

func TestParseMentions(t *testing.T) {
    require.Equal(t, []string{"marcus"}, ParseMentions("Hey @marcus, check this"))
    require.Equal(t, []string{"a", "b"}, ParseMentions("@a and @b"))
    require.Empty(t, ParseMentions("no mentions here"))
    require.Empty(t, ParseMentions("`@code` is not a mention"))
    require.Empty(t, ParseMentions("```\n@fence\n```"))
    require.Equal(t, []string{"real"}, ParseMentions("```\n@fence\n``` but @real is"))
    require.Equal(t, []string{"self"}, ParseMentions("@self @self")) // dedup
}
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/core/comments/... -v
```

Expected:

```text
FAIL: undefined: ParseMentions
```

- [ ] **Step 3: Implement the minimal change**

Create `internal/core/comments/mentions.go`:

```go
package comments

import (
    "regexp"
    "strings"
)

var mentionRe = regexp.MustCompile(`@([A-Za-z0-9_-]+)`)

func ParseMentions(body string) []string {
    // Strip code fences first
    cleaned := stripCodeFences(body)
    // Strip inline backticks
    cleaned = stripInlineCode(cleaned)

    matches := mentionRe.FindAllStringSubmatch(cleaned, -1)
    seen := make(map[string]struct{})
    var out []string
    for _, m := range matches {
        key := strings.ToLower(m[1])
        if _, ok := seen[key]; !ok {
            seen[key] = struct{}{}
            out = append(out, key)
        }
    }
    return out
}

func stripCodeFences(s string) string {
    re := regexp.MustCompile("```[^`]*```")
    return re.ReplaceAllString(s, "")
}

func stripInlineCode(s string) string {
    re := regexp.MustCompile("`[^`]*`")
    return re.ReplaceAllString(s, "")
}
```

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/core/comments/... -v
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./... -count=1
```

Expected:

```text
PASS
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/odin-os && git add internal/core/comments/mentions.go internal/core/comments/mentions_test.go
cd /home/orchestrator/odin-os && git commit -m "feat: mention parser for task comments"
```

---

## Task 3: Comment and Blocker Services

**Purpose:** Add domain services that wrap store methods with validation and mention parsing, following the existing `companions.Service` pattern.

**Files:**
- Create: `internal/core/comments/service.go`
- Create: `internal/core/comments/service_test.go`
- Create: `internal/core/blockers/service.go`
- Create: `internal/core/blockers/service_test.go`

**Acceptance Criteria:**
- [ ] `comments.Service.CreateComment` validates task existence, saves comment, indexes valid mentions, skips invalid ones.
- [ ] `blockers.Service.CreateBlocker` validates task existence and saves blocker.
- [ ] Services use real store in tests (no mocks).

- [ ] **Step 1: Write the failing test**

Create `internal/core/comments/service_test.go`:

```go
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

    // Bootstrap workspace, project, companion, task via store helpers
    // ...

    svc := Service{Store: store}
    comment, err := svc.CreateComment(ctx, CreateCommentParams{
        TaskID:            taskID,
        AuthorCompanionID: &companionID,
        Body:              "Hey @valid and @invalid_key",
    })
    require.NoError(t, err)
    require.Equal(t, "Hey @valid and @invalid_key", comment.Body)

    mentions, err := store.ListTaskCommentMentions(ctx, sqlite.ListTaskCommentMentionsParams{CommentID: comment.ID})
    require.NoError(t, err)
    require.Len(t, mentions, 1)
}
```

Create `internal/core/blockers/service_test.go` with a similar blocker creation test.

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/core/comments/... ./internal/core/blockers/... -v
```

Expected:

```text
FAIL: undefined: Service, CreateCommentParams, etc.
```

- [ ] **Step 3: Implement the minimal change**

Create `internal/core/comments/service.go`:

```go
package comments

import (
    "context"
    "fmt"
    "odin-os/internal/store/sqlite"
)

type Service struct {
    Store *sqlite.Store
}

type CreateCommentParams struct {
    TaskID            int64
    AuthorCompanionID *int64
    Body              string
}

func (s Service) CreateComment(ctx context.Context, params CreateCommentParams) (sqlite.TaskComment, error) {
    if s.Store == nil {
        return sqlite.TaskComment{}, fmt.Errorf("comment store is required")
    }
    // Validate task exists
    if _, err := s.Store.GetTask(ctx, params.TaskID); err != nil {
        return sqlite.TaskComment{}, fmt.Errorf("task not found: %w", err)
    }
    comment, err := s.Store.CreateTaskComment(ctx, sqlite.CreateTaskCommentParams{
        TaskID:            params.TaskID,
        AuthorCompanionID: params.AuthorCompanionID,
        Body:              params.Body,
    })
    if err != nil {
        return sqlite.TaskComment{}, err
    }
    // Index mentions
    for _, key := range ParseMentions(params.Body) {
        companion, err := s.Store.GetCompanionByKey(ctx, 0, key) // workspace ID resolved by caller in practice
        if err != nil {
            continue // skip invalid mentions
        }
        _, _ = s.Store.CreateTaskCommentMention(ctx, sqlite.CreateTaskCommentMentionParams{
            CommentID:            comment.ID,
            MentionedCompanionID: companion.ID,
        })
    }
    return comment, nil
}

func (s Service) ListComments(ctx context.Context, taskID int64) ([]sqlite.TaskComment, error) {
    if s.Store == nil {
        return nil, fmt.Errorf("comment store is required")
    }
    return s.Store.ListTaskComments(ctx, sqlite.ListTaskCommentsParams{TaskID: taskID})
}
```

Create `internal/core/blockers/service.go`:

```go
package blockers

import (
    "context"
    "fmt"
    "odin-os/internal/store/sqlite"
)

type Service struct {
    Store *sqlite.Store
}

type CreateBlockerParams struct {
    TaskID            int64
    AuthorCompanionID *int64
    Summary           string
    Details           string
}

type ResolveBlockerParams struct {
    ID                    int64
    ResolvedByCompanionID *int64
}

func (s Service) CreateBlocker(ctx context.Context, params CreateBlockerParams) (sqlite.TaskBlocker, error) {
    if s.Store == nil {
        return sqlite.TaskBlocker{}, fmt.Errorf("blocker store is required")
    }
    if _, err := s.Store.GetTask(ctx, params.TaskID); err != nil {
        return sqlite.TaskBlocker{}, fmt.Errorf("task not found: %w", err)
    }
    return s.Store.CreateTaskBlocker(ctx, sqlite.CreateTaskBlockerParams{
        TaskID:            params.TaskID,
        AuthorCompanionID: params.AuthorCompanionID,
        Summary:           params.Summary,
        Details:           params.Details,
    })
}

func (s Service) ResolveBlocker(ctx context.Context, params ResolveBlockerParams) (sqlite.TaskBlocker, error) {
    if s.Store == nil {
        return sqlite.TaskBlocker{}, fmt.Errorf("blocker store is required")
    }
    return s.Store.ResolveTaskBlocker(ctx, sqlite.ResolveTaskBlockerParams{
        ID:                    params.ID,
        ResolvedByCompanionID: params.ResolvedByCompanionID,
    })
}

func (s Service) ListBlockers(ctx context.Context, taskID int64) ([]sqlite.TaskBlocker, error) {
    if s.Store == nil {
        return nil, fmt.Errorf("blocker store is required")
    }
    return s.Store.ListTaskBlockers(ctx, sqlite.ListTaskBlockersParams{TaskID: taskID})
}
```

Note: `CreateTaskCommentMention`, `ListTaskCommentMentions`, `CreateTaskCommentMentionParams`, `ListTaskCommentMentionsParams` must also be added to the store and models in Task 1. Add them there if not already present.

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/core/comments/... ./internal/core/blockers/... -v
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os && make test
```

Expected:

```text
PASS
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/odin-os && git add internal/core/comments/ internal/core/blockers/
cd /home/orchestrator/odin-os && git commit -m "feat: comment and blocker services"
```

---

## Task 4: CLI Parsers, Views, and Wiring

**Purpose:** Expose comments and blockers to operators via the CLI.

**Files:**
- Modify: `internal/cli/commands/companion.go`
- Modify: `internal/cli/commands/companion_test.go`
- Modify: `internal/cli/commands/task.go`
- Modify: `internal/cli/commands/task_test.go`
- Modify: `internal/app/lifecycle/run.go`

**Acceptance Criteria:**
- [ ] `odin companion comment --task <key> --text "..."` parses and validates.
- [ ] `odin companion block --task <key> --summary "..." --details "..."` parses and validates.
- [ ] `odin companion resolve-block --blocker-id <id>` parses and validates.
- [ ] `odin task comments <key>` and `odin task blockers <key>` parse and validate.
- [ ] CLI wiring calls services and emits JSON or human-readable output.

- [ ] **Step 1: Write the failing test**

Update `internal/cli/commands/companion_test.go`:

```go
func TestParseCompanion_Comment(t *testing.T) {
    cmd, err := ParseCompanion([]string{"comment", "--task", "ODN-123", "--text", "Hello @marcus"})
    require.NoError(t, err)
    require.Equal(t, "comment", cmd.Name)
    require.Equal(t, "ODN-123", cmd.TaskKey)
    require.Equal(t, "Hello @marcus", cmd.Text)
}

func TestParseCompanion_Block(t *testing.T) {
    cmd, err := ParseCompanion([]string{"block", "--task", "ODN-123", "--summary", "Missing env", "--details", "API key not set"})
    require.NoError(t, err)
    require.Equal(t, "block", cmd.Name)
    require.Equal(t, "ODN-123", cmd.TaskKey)
    require.Equal(t, "Missing env", cmd.Summary)
    require.Equal(t, "API key not set", cmd.Details)
}
```

Update `internal/cli/commands/task_test.go` similarly for `comments` and `blockers` subcommands.

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/cli/commands/... -run "TestParseCompanion_Comment|TestParseCompanion_Block|TestParseTask_Comments|TestParseTask_Blockers" -v
```

Expected:

```text
FAIL: unknown companion argument: --task
```

- [ ] **Step 3: Implement the minimal change**

Update `internal/cli/commands/companion.go`:

```go
type CompanionCommand struct {
    // ... existing fields ...
    ProjectKey string
    TaskKey    string
    Text       string
    Summary    string
    Details    string
    BlockerID  int64
}

// Add to ParseCompanion switch
case "comment", "block", "resolve-block":
```

Add arg parsing for `--project`, `--task`, `--text`, `--summary`, `--details`, `--blocker-id`.

Add view structs:

```go
type CommentView struct {
    ID        int64     `json:"id"`
    Author    string    `json:"author"`
    Body      string    `json:"body"`
    CreatedAt time.Time `json:"created_at"`
}

type BlockerView struct {
    ID        int64     `json:"id"`
    Author    string    `json:"author"`
    Summary   string    `json:"summary"`
    Status    string    `json:"status"`
    CreatedAt time.Time `json:"created_at"`
}
```

Update `internal/cli/commands/task.go`:

```go
// Add to ParseTask switch
case "comments", "blockers":
```

Add `ProjectKey` and `TaskKey` fields to `TaskCommand` and parse `--project` and `--task` for these subcommands.

Add view structs:

```go
type TaskCommentsView struct {
    TaskKey  string        `json:"task_key"`
    Comments []CommentView `json:"comments"`
}

type TaskBlockersView struct {
    TaskKey  string        `json:"task_key"`
    Blockers []BlockerView `json:"blockers"`
}
```

Update `internal/app/lifecycle/run.go`:

Add cases to `runCompanion`:

```go
case "comment":
    commentService := comments.Service{Store: app.Store}
    project, err := app.Store.GetProjectByKey(ctx, command.ProjectKey)
    // ... handle error ...
    task, err := app.Store.GetTaskByProjectAndKey(ctx, project.ID, command.TaskKey)
    // ... handle error ...
    comment, err := commentService.CreateComment(ctx, comments.CreateCommentParams{
        TaskID:            task.ID,
        AuthorCompanionID: nil, // human operator
        Body:              command.Text,
    })
    // ... emit CommentView JSON or human text ...

case "block":
    blockerService := blockers.Service{Store: app.Store}
    project, err := app.Store.GetProjectByKey(ctx, command.ProjectKey)
    // ...
    task, err := app.Store.GetTaskByProjectAndKey(ctx, project.ID, command.TaskKey)
    // ...
    blocker, err := blockerService.CreateBlocker(ctx, blockers.CreateBlockerParams{...})
    // ... emit BlockerView ...

case "resolve-block":
    blockerService := blockers.Service{Store: app.Store}
    blocker, err := blockerService.ResolveBlocker(ctx, blockers.ResolveBlockerParams{ID: command.BlockerID})
    // ... emit BlockerView ...
```

Add cases to `runTask`:

```go
case "comments":
    commentService := comments.Service{Store: app.Store}
    project, err := app.Store.GetProjectByKey(ctx, command.ProjectKey)
    // ...
    task, err := app.Store.GetTaskByProjectAndKey(ctx, project.ID, command.TaskKey)
    // ...
    list, err := commentService.ListComments(ctx, task.ID)
    // ... emit TaskCommentsView ...

case "blockers":
    blockerService := blockers.Service{Store: app.Store}
    project, err := app.Store.GetProjectByKey(ctx, command.ProjectKey)
    // ...
    task, err := app.Store.GetTaskByProjectAndKey(ctx, project.ID, command.TaskKey)
    // ...
    list, err := blockerService.ListBlockers(ctx, task.ID)
    // ... emit TaskBlockersView ...
```

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/cli/commands/... -run "TestParseCompanion_Comment|TestParseCompanion_Block|TestParseTask_Comments|TestParseTask_Blockers" -v
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os && make test
```

Expected:

```text
PASS
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/odin-os && git add internal/cli/commands/companion.go internal/cli/commands/companion_test.go internal/cli/commands/task.go internal/cli/commands/task_test.go internal/app/lifecycle/run.go
cd /home/orchestrator/odin-os && git commit -m "feat: CLI parsers, views, and wiring for comments and blockers"
```

---

## Task 5: Overview Projections and TUI Rendering

**Purpose:** Surface comment counts, blocker counts, and companion identity in the operator dashboard.

**Files:**
- Modify: `internal/runtime/projections/projections.go`
- Modify: `internal/cli/overview/service.go`
- Modify: `internal/cli/tui/sections.go`
- Modify: `internal/cli/tui/theme.go`

**Acceptance Criteria:**
- [ ] `odin overview --json` includes `comment_count`, `open_blocker_count`, and `companion_display` per work item.
- [ ] `odin tui` Work Items table shows companion icon+name, comment count, and blocker count.
- [ ] New columns collapse gracefully on narrow terminals.

- [ ] **Step 1: Write the failing test**

Add TUI snapshot test or overview service test that asserts the new fields exist. For example, in `internal/cli/overview/service_test.go` (or create it if absent), assert that `Build` returns `WorkItemSummary` with non-zero `CommentCount` when comments exist.

If no overview service test file exists, add a lightweight test in `internal/cli/tui/` or `internal/cli/overview/` that calls the projection functions directly:

```go
func TestListTaskCommentCounts(t *testing.T) {
    // setup store with comments ...
    counts, err := projections.ListTaskCommentCounts(ctx, store.DB())
    require.NoError(t, err)
    require.NotEmpty(t, counts)
}
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/projections/... -run TestListTaskCommentCounts -v
```

Expected:

```text
FAIL: undefined: ListTaskCommentCounts
```

- [ ] **Step 3: Implement the minimal change**

Update `internal/runtime/projections/projections.go`:

```go
type TaskCommentCountView struct {
    TaskID int64 `json:"task_id"`
    Count  int   `json:"count"`
}

func ListTaskCommentCounts(ctx context.Context, queryer Queryer) ([]TaskCommentCountView, error) {
    rows, err := queryer.QueryContext(ctx, `
        SELECT task_id, COUNT(*) FROM task_comments GROUP BY task_id
    `)
    // ... scan into []TaskCommentCountView ...
}

type TaskBlockerCountView struct {
    TaskID int64 `json:"task_id"`
    Count  int   `json:"count"`
}

func ListTaskBlockerCounts(ctx context.Context, queryer Queryer) ([]TaskBlockerCountView, error) {
    rows, err := queryer.QueryContext(ctx, `
        SELECT task_id, COUNT(*) FROM task_blockers WHERE status = 'open' GROUP BY task_id
    `)
    // ... scan into []TaskBlockerCountView ...
}
```

Update `internal/cli/overview/service.go`:

```go
type WorkItemSummary struct {
    // ... existing fields ...
    CommentCount     int    `json:"comment_count"`
    OpenBlockerCount int    `json:"open_blocker_count"`
    CompanionDisplay *CompanionDisplay `json:"companion_display,omitempty"`
}

type CompanionDisplay struct {
    Name string `json:"name"`
    Icon string `json:"icon"`
    Color string `json:"color"`
}

type CompanionSummary struct {
    // ... existing fields ...
    DisplayName string `json:"display_name"`
    Icon        string `json:"icon"`
    Color       string `json:"color"`
}
```

In `Build`, after fetching `ListTaskStatusViews`, also fetch:
- `commentCounts, _ := projections.ListTaskCommentCounts(ctx, service.Store.DB())`
- `blockerCounts, _ := projections.ListTaskBlockerCounts(ctx, service.Store.DB())`

Map them into `WorkItemSummary` by `TaskID`. For companion display, fetch companion by ID and populate `CompanionDisplay{Name: coalesce(display_name, title), Icon: icon, Color: color}`.

Update `internal/cli/tui/sections.go`:

In `renderWorkItems`, update row building:

```go
companionDisplay := "-"
if item.CompanionDisplay != nil {
    companionDisplay = fmt.Sprintf("%s %s", item.CompanionDisplay.Icon, item.CompanionDisplay.Name)
} else if item.CompanionKey != nil {
    companionDisplay = *item.CompanionKey
}

comments := ""
if item.CommentCount > 0 {
    comments = fmt.Sprintf("💬 %d", item.CommentCount)
}

blockers := ""
if item.OpenBlockerCount > 0 {
    blockers = blockerBadgeStyle.Render(fmt.Sprintf("🚧 %d", item.OpenBlockerCount))
}

rows = append(rows, []string{
    item.WorkItemKey,
    truncateWidth(item.Title, 20),
    status,
    companionDisplay,
    runStatus,
    comments,
    blockers,
})
```

Update headers to `"KEY", "TITLE", "STATUS", "COMPANION", "RUN", "COMMENTS", "BLOCKERS"`.

Update `internal/cli/tui/theme.go`:

```go
func blockerBadgeStyle() lipgloss.Style {
    return lipgloss.NewStyle().Foreground(colorAttention) // or colorError if defined
}
```

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/projections/... -run TestListTaskCommentCounts -v
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os && make test
```

Expected:

```text
PASS
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/odin-os && git add internal/runtime/projections/projections.go internal/cli/overview/service.go internal/cli/tui/sections.go internal/cli/tui/theme.go
cd /home/orchestrator/odin-os && git commit -m "feat: overview projections and TUI rendering for agent comments and blockers"
```

---

## Task 6: Final Verification

**Purpose:** Confirm the entire slice works end-to-end and leaves the repo green.

**Files:** None new.

**Acceptance Criteria:**
- [ ] Full test suite passes.
- [ ] No new lint errors.
- [ ] `odin tui` renders without panic.
- [ ] `odin overview --json` includes new fields.

- [ ] **Step 1: Run the full test suite**

Run:

```bash
cd /home/orchestrator/odin-os && make test
```

Expected:

```text
PASS (all packages)
```

- [ ] **Step 2: Run lint**

Run:

```bash
cd /home/orchestrator/odin-os && make lint
```

Expected:

```text
PASS (no vet errors)
```

- [ ] **Step 3: Smoke test CLI commands**

Run:

```bash
cd /home/orchestrator/odin-os && go run ./cmd/odin companion create --key test-agent --title "Test Agent" --display-name "Testy" --icon "🧪" --color "blue"
cd /home/orchestrator/odin-os && go run ./cmd/odin companion comment --task TEST-1 --text "Hello @test-agent"
cd /home/orchestrator/odin-os && go run ./cmd/odin companion block --task TEST-1 --summary "Test blocker"
cd /home/orchestrator/odin-os && go run ./cmd/odin task comments TEST-1
cd /home/orchestrator/odin-os && go run ./cmd/odin task blockers TEST-1
cd /home/orchestrator/odin-os && go run ./cmd/odin overview --json | jq '.work_items[0] | {comment_count, open_blocker_count, companion_display}'
```

Expected:

```text
JSON output includes populated comment_count, open_blocker_count, and companion_display.
```

- [ ] **Step 4: Commit any fixes**

If any fixes were needed:

```bash
cd /home/orchestrator/odin-os && git add -A
cd /home/orchestrator/odin-os && git commit -m "fix: final verification adjustments for agents as teammates"
```

---

## Final Verification

Run:

```bash
cd /home/orchestrator/odin-os && make ci
```

Expected:

```text
All commands pass.
```

---

## Rollout Notes

- Database migration `0053` is idempotent and applies on next `odin` startup or `make test`.
- Existing companions are backfilled with `icon = '🤖'` and `color = 'white'`.
- No feature flags or environment variables required.
- No external service dependencies.
