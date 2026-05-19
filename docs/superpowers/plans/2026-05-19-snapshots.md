# Snapshots Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use `superpowers:subagent-driven-development` for task-by-task execution or `superpowers:executing-plans` for inline execution. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Implement the Snapshots framework — migrations, store layer, service, CLI, HTTP API, and automatic integration hooks — so every PR (and other governed objects) becomes fully traceable with searchable, layered snapshot views.

**Source of Truth:** `docs/superpowers/specs/2026-05-19-snapshots-design.md`

**Architecture:** Hybrid materialized views over canonical events. SQLite tables for snapshots, events, states, decisions, and annotations; FTS5 for full-text search; eager materialization on write; thin `SnapshotRecorder` helper called from existing service layers.

**Tech Stack:** Go, SQLite (with FTS5), existing odin-os store/service/cli/http patterns.

**Verification Strategy:** Unit tests for store methods, service logic, CLI parsing, and HTTP handlers. Integration test proving automatic snapshot creation on PR review transition. Final `go test ./...` and `make ci` subset.

**Approval Source:** User-approved design via interactive brainstorming session.

---

## File Map

- **Create:** `internal/store/sqlite/migrations/0052_snapshots.sql`
  - Responsibility: Database schema for snapshots, snapshot_events, snapshot_states, snapshot_decisions, snapshot_annotations, and snapshot_search FTS5 table.
  - Used by: Migration runner on startup.

- **Modify:** `internal/store/sqlite/models.go`
  - Current responsibility: Hand-written Go structs for all store entities.
  - Planned change: Add Snapshot, SnapshotEvent, SnapshotState, SnapshotDecision, SnapshotAnnotation structs.

- **Create:** `internal/store/sqlite/snapshots.go`
  - Responsibility: Store methods for snapshots (Create, Get, List, Search, Archive, Annotate, CreateEvent, MaterializeState, MaterializeDecision, UpdateFTS).
  - Used by: Snapshot service and HTTP handlers.

- **Create:** `internal/store/sqlite/snapshots_test.go`
  - Covers: CRUD, filtering, FTS search, event replay.

- **Modify:** `internal/runtime/events/events.go`
  - Current responsibility: Event type constants and payload structs.
  - Planned change: Add `StreamSnapshot`, `EventSnapshotCreated`, `SnapshotCreatedPayload`.

- **Create:** `internal/runtime/snapshots/service.go`
  - Responsibility: `SnapshotRecorder` and `Service` with methods Create, Show, List, Search, Feed, Annotate, Archive.
  - Used by: CLI commands, HTTP handlers, and integration hooks in lifecycle/approvals/runs services.

- **Create:** `internal/runtime/snapshots/service_test.go`
  - Covers: Recorder logic, materialization, event emission, scope filtering.

- **Create:** `internal/cli/commands/snapshot.go`
  - Responsibility: Parse `odin snapshot ...` commands and execute them via SnapshotService.
  - Used by: REPL shell.

- **Create:** `internal/cli/commands/snapshot_test.go`
  - Covers: Command parsing, flag validation.

- **Modify:** `internal/cli/repl/shell.go`
  - Current responsibility: Routes slash commands to handlers.
  - Planned change: Add `"snapshot"` case routing to snapshot command handler.

- **Create:** `internal/api/http/snapshots.go`
  - Responsibility: HTTP handlers for snapshot routes (create, show, list, search, feed, annotate, archive).
  - Used by: `NewOperationalHandler` mux.

- **Create:** `internal/api/http/snapshots_test.go`
  - Covers: All handler routes, auth, validation, pagination.

- **Modify:** `internal/api/http/operational.go`
  - Current responsibility: Registers all operational HTTP routes.
  - Planned change: Add snapshot route registrations to the mux.

- **Modify:** `internal/app/lifecycle/review_pull_request.go`
  - Current responsibility: PR review handoff logic.
  - Planned change: Call `SnapshotRecorder` after successful review state transition.

- **Modify:** `internal/runtime/approvals/service.go`
  - Current responsibility: Approval resolution.
  - Planned change: Call `SnapshotRecorder` after approval resolution (approve/deny/clarify).

- **Modify:** `internal/runtime/runs/service.go`
  - Current responsibility: Run attempt lifecycle.
  - Planned change: Call `SnapshotRecorder` in `Complete` when a run reaches terminal status.

- **Create:** `tests/integration/snapshot_automatic_test.go`
  - Covers: End-to-end automatic snapshot creation when a PR review is accepted.

---

## Task 1: Migration and Store Layer

**Purpose:** Create the database schema and store methods so all other layers have persistence.

**Files:**
- Create: `internal/store/sqlite/migrations/0052_snapshots.sql`
- Modify: `internal/store/sqlite/models.go`
- Create: `internal/store/sqlite/snapshots.go`
- Create: `internal/store/sqlite/snapshots_test.go`

**Acceptance Criteria:**
- [ ] Migration runs cleanly and creates all tables with correct constraints and indexes.
- [ ] Store models compile and match schema.
- [ ] Store methods support CRUD, list filtering, FTS search, and annotation.
- [ ] All new store methods have passing unit tests.

- [ ] **Step 1: Write the migration**

Create `internal/store/sqlite/migrations/0052_snapshots.sql` with the schema from the design spec (snapshots, snapshot_events, snapshot_states, snapshot_decisions, snapshot_annotations, snapshot_search FTS5, indexes).

- [ ] **Step 2: Add store models**

Add to `internal/store/sqlite/models.go`:

```go
type Snapshot struct {
    ID           int64
    SnapshotKey  string
    WorkspaceID  int64
    InitiativeID *int64
    Scope        string
    ScopeKey     string
    ObjectType   string
    ObjectID     int64
    ObjectKey    string
    Kind         string
    TriggeredBy  string
    Status       string
    Summary      string
    CapturedAt   time.Time
    CreatedAt    time.Time
}

type SnapshotEvent struct {
    ID         int64
    SnapshotID int64
    EventType  string
    Actor      string
    PayloadJSON string
    OccurredAt time.Time
}

type SnapshotState struct {
    ID         int64
    SnapshotID int64
    StateJSON  string
    StateHash  string
    CapturedAt time.Time
}

type SnapshotDecision struct {
    ID           int64
    SnapshotID   int64
    DecisionType string
    Outcome      string
    Reasoning    string
    Actor        string
    DecidedAt    time.Time
}

type SnapshotAnnotation struct {
    ID              int64
    SnapshotID      int64
    AnnotationType  string
    Content         string
    Actor           string
    CreatedAt       time.Time
}
```

And parameter structs: `CreateSnapshotParams`, `ListSnapshotsParams`, `GetSnapshotParams`, `CreateSnapshotEventParams`, `CreateSnapshotStateParams`, `CreateSnapshotDecisionParams`, `CreateSnapshotAnnotationParams`, `ArchiveSnapshotParams`, `SearchSnapshotsParams`.

- [ ] **Step 3: Implement store methods**

Create `internal/store/sqlite/snapshots.go` with methods:
- `CreateSnapshot`, `GetSnapshotByKey`, `ListSnapshots`, `ArchiveSnapshot`
- `CreateSnapshotEvent`, `ListSnapshotEvents`
- `CreateSnapshotState`, `GetSnapshotState`
- `CreateSnapshotDecision`, `ListSnapshotDecisions`
- `CreateSnapshotAnnotation`, `ListSnapshotAnnotations`
- `SearchSnapshots` (FTS5 query)

- [ ] **Step 4: Write failing store tests**

Create `internal/store/sqlite/snapshots_test.go`:

```go
func TestSnapshotCRUD(t *testing.T) { /* create, get, list, archive */ }
func TestSnapshotEventAppendOnly(t *testing.T) { /* events append, no update */ }
func TestSnapshotMaterializedState(t *testing.T) { /* state blob roundtrip */ }
func TestSnapshotDecisionJournal(t *testing.T) { /* decision ordering */ }
func TestSnapshotAnnotations(t *testing.T) { /* note/tag/milestone */ }
func TestSnapshotFTSSearch(t *testing.T) { /* full-text search */ }
```

- [ ] **Step 5: Run narrow tests and confirm failure**

```bash
cd /home/orchestrator/odin-os && go test ./internal/store/sqlite -run TestSnapshot -v
```

Expected: FAIL because methods/symbols not yet defined.

- [ ] **Step 6: Implement minimal store methods**

Implement the methods in `snapshots.go` to satisfy tests.

- [ ] **Step 7: Run narrow tests and confirm pass**

```bash
cd /home/orchestrator/odin-os && go test ./internal/store/sqlite -run TestSnapshot -v
```

Expected: PASS.

- [ ] **Step 8: Run broader store tests**

```bash
cd /home/orchestrator/odin-os && go test ./internal/store/sqlite -v
```

Expected: PASS (no regressions).

- [ ] **Step 9: Commit**

```bash
cd /home/orchestrator/odin-os && git add internal/store/sqlite/migrations/0052_snapshots.sql internal/store/sqlite/models.go internal/store/sqlite/snapshots.go internal/store/sqlite/snapshots_test.go
cd /home/orchestrator/odin-os && git commit -m "feat: snapshot store layer — migrations, models, CRUD, FTS search"
```

---

## Task 2: Snapshot Service and Event Types

**Purpose:** Build the `SnapshotRecorder` and `Service` that orchestrate snapshot creation, materialization, event emission, and integrity.

**Files:**
- Modify: `internal/runtime/events/events.go`
- Create: `internal/runtime/snapshots/service.go`
- Create: `internal/runtime/snapshots/service_test.go`

**Acceptance Criteria:**
- [ ] `EventSnapshotCreated` and `StreamSnapshot` exist in events package.
- [ ] `SnapshotRecorder` creates snapshots with events, materialized rows, and FTS updates.
- [ ] `SnapshotRecorder` emits a `runtimeevents.Record` on creation.
- [ ] Service supports manual creation, show, list, search, feed, annotate, archive.
- [ ] All service tests pass.

- [ ] **Step 1: Add event types**

In `internal/runtime/events/events.go`, add:

```go
const (
    StreamSnapshot StreamType = "snapshot"
)

const (
    EventSnapshotCreated Type = "snapshot.created"
)

type SnapshotCreatedPayload struct {
    SnapshotKey string `json:"snapshot_key"`
    ObjectType  string `json:"object_type"`
    ObjectID    int64  `json:"object_id"`
    Kind        string `json:"kind"`
}
```

- [ ] **Step 2: Write failing service tests**

Create `internal/runtime/snapshots/service_test.go`:

```go
func TestRecorderCreatesSnapshotWithEvent(t *testing.T) { /* */ }
func TestRecorderMaterializesState(t *testing.T) { /* */ }
func TestRecorderMaterializesDecision(t *testing.T) { /* */ }
func TestRecorderEmitsEvent(t *testing.T) { /* verify runtimeevents.Record */ }
func TestServiceSearch(t *testing.T) { /* */ }
func TestServiceFeed(t *testing.T) { /* */ }
func TestServiceAnnotate(t *testing.T) { /* */ }
```

- [ ] **Step 3: Run narrow tests and confirm failure**

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/snapshots -v
```

Expected: FAIL because package/service does not exist.

- [ ] **Step 4: Implement service**

Create `internal/runtime/snapshots/service.go`:

```go
package snapshots

import (
    "context"
    "crypto/sha256"
    "encoding/hex"
    "encoding/json"
    "fmt"
    "time"

    runtimeevents "odin-os/internal/runtime/events"
    "odin-os/internal/store/sqlite"
)

type Service struct {
    Store *sqlite.Store
}

type Recorder struct {
    Store *sqlite.Store
}

type CreateParams struct {
    WorkspaceID  int64
    InitiativeID *int64
    Scope        string
    ScopeKey     string
    ObjectType   string
    ObjectID     int64
    ObjectKey    string
    Kind         string
    TriggeredBy  string
    Summary      string
    StateJSON    string
    Decision     *DecisionInput
    CapturedAt   time.Time
}

type DecisionInput struct {
    DecisionType string
    Outcome      string
    Reasoning    string
    Actor        string
}

func (r *Recorder) Record(ctx context.Context, params CreateParams) (sqlite.Snapshot, error) {
    // 1. Create snapshot row
    // 2. Write state_captured or decision_recorded event
    // 3. Materialize state or decision
    // 4. Update FTS
    // 5. Emit runtime event
}

func (s *Service) Show(ctx context.Context, snapshotKey string) (SnapshotView, error) { /* */ }
func (s *Service) List(ctx context.Context, params sqlite.ListSnapshotsParams) ([]sqlite.Snapshot, error) { /* */ }
func (s *Service) Search(ctx context.Context, query string, limit int) ([]sqlite.Snapshot, error) { /* */ }
func (s *Service) Feed(ctx context.Context, limit int, cursor string) ([]sqlite.Snapshot, string, error) { /* */ }
func (s *Service) Annotate(ctx context.Context, snapshotKey string, annotationType string, content string, actor string) error { /* */ }
func (s *Service) Archive(ctx context.Context, snapshotKey string) error { /* */ }

type SnapshotView struct {
    Snapshot    sqlite.Snapshot
    State       *sqlite.SnapshotState
    Decisions   []sqlite.SnapshotDecision
    Events      []sqlite.SnapshotEvent
    Annotations []sqlite.SnapshotAnnotation
}
```

Implement `Record` to eagerly materialize and emit events. Use `appendEventTx` pattern for event emission.

- [ ] **Step 5: Run narrow tests and confirm pass**

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/snapshots -v
```

Expected: PASS.

- [ ] **Step 6: Run broader tests**

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/... -v
```

Expected: PASS.

- [ ] **Step 7: Commit**

```bash
cd /home/orchestrator/odin-os && git add internal/runtime/events/events.go internal/runtime/snapshots/service.go internal/runtime/snapshots/service_test.go
cd /home/orchestrator/odin-os && git commit -m "feat: snapshot service — recorder, materialization, event emission"
```

---

## Task 3: CLI Commands

**Purpose:** Give operators shell commands to create, list, search, feed, show, annotate, and archive snapshots.

**Files:**
- Create: `internal/cli/commands/snapshot.go`
- Create: `internal/cli/commands/snapshot_test.go`
- Modify: `internal/cli/repl/shell.go`

**Acceptance Criteria:**
- [ ] `odin snapshot create`, `show`, `list`, `search`, `feed`, `annotate`, `archive` are parseable.
- [ ] Shell routes `snapshot` commands to the handler.
- [ ] CLI tests pass.

- [ ] **Step 1: Write failing CLI tests**

Create `internal/cli/commands/snapshot_test.go`:

```go
func TestParseSnapshotCreate(t *testing.T) { /* */ }
func TestParseSnapshotList(t *testing.T) { /* */ }
func TestParseSnapshotSearch(t *testing.T) { /* */ }
func TestParseSnapshotAnnotate(t *testing.T) { /* */ }
```

- [ ] **Step 2: Run narrow tests and confirm failure**

```bash
cd /home/orchestrator/odin-os && go test ./internal/cli/commands -run TestParseSnapshot -v
```

Expected: FAIL.

- [ ] **Step 3: Implement CLI parser and runner**

Create `internal/cli/commands/snapshot.go` with:

```go
package commands

import (
    "context"
    "fmt"
    "io"
    "strconv"
    "strings"

    "odin-os/internal/runtime/snapshots"
    "odin-os/internal/store/sqlite"
)

type SnapshotCommand struct {
    Action       string
    SnapshotKey  string
    ObjectType   string
    ObjectID     int64
    Summary      string
    Kind         string
    InitiativeKey string
    Limit        int
    Query        string
    AnnotationType string
    Content      string
    JSON         bool
}

func ParseSnapshot(args []string) (SnapshotCommand, error) { /* */ }
func RunSnapshot(ctx context.Context, store *sqlite.Store, args []string, stdout io.Writer) error { /* */ }
```

- [ ] **Step 4: Wire shell routing**

In `internal/cli/repl/shell.go`, add to the command switch:

```go
case "snapshot":
    return commands.RunSnapshot(ctx, shell.env.Store, command.Args, stdout)
```

- [ ] **Step 5: Run narrow tests and confirm pass**

```bash
cd /home/orchestrator/odin-os && go test ./internal/cli/commands -run TestParseSnapshot -v
```

Expected: PASS.

- [ ] **Step 6: Run broader CLI tests**

```bash
cd /home/orchestrator/odin-os && go test ./internal/cli/... -v
```

Expected: PASS.

- [ ] **Step 7: Commit**

```bash
cd /home/orchestrator/odin-os && git add internal/cli/commands/snapshot.go internal/cli/commands/snapshot_test.go internal/cli/repl/shell.go
cd /home/orchestrator/odin-os && git commit -m "feat: snapshot CLI — create, list, search, feed, show, annotate, archive"
```

---

## Task 4: HTTP API Handlers

**Purpose:** Expose snapshots through the operational HTTP API.

**Files:**
- Create: `internal/api/http/snapshots.go`
- Create: `internal/api/http/snapshots_test.go`
- Modify: `internal/api/http/operational.go`

**Acceptance Criteria:**
- [ ] `POST /api/snapshots`, `GET /api/snapshots/:key`, `GET /api/snapshots`, `GET /api/snapshots/search`, `GET /api/snapshots/feed`, `POST /api/snapshots/:key/annotations`, `POST /api/snapshots/:key/archive` are registered and functional.
- [ ] Handlers enforce scope filtering.
- [ ] Handler tests pass.

- [ ] **Step 1: Write failing handler tests**

Create `internal/api/http/snapshots_test.go`:

```go
func TestSnapshotCreate(t *testing.T) { /* POST /api/snapshots */ }
func TestSnapshotShow(t *testing.T) { /* GET /api/snapshots/:key */ }
func TestSnapshotList(t *testing.T) { /* GET /api/snapshots?object_type=... */ }
func TestSnapshotSearch(t *testing.T) { /* GET /api/snapshots/search?q=... */ }
func TestSnapshotFeed(t *testing.T) { /* GET /api/snapshots/feed */ }
func TestSnapshotAnnotate(t *testing.T) { /* POST annotations */ }
func TestSnapshotArchive(t *testing.T) { /* POST archive */ }
```

- [ ] **Step 2: Run narrow tests and confirm failure**

```bash
cd /home/orchestrator/odin-os && go test ./internal/api/http -run TestSnapshot -v
```

Expected: FAIL.

- [ ] **Step 3: Implement handlers**

Create `internal/api/http/snapshots.go` with handler functions:

```go
func handleSnapshotCreate(deps Dependencies) http.HandlerFunc { /* */ }
func handleSnapshotShow(deps Dependencies) http.HandlerFunc { /* */ }
func handleSnapshotList(deps Dependencies) http.HandlerFunc { /* */ }
func handleSnapshotSearch(deps Dependencies) http.HandlerFunc { /* */ }
func handleSnapshotFeed(deps Dependencies) http.HandlerFunc { /* */ }
func handleSnapshotAnnotate(deps Dependencies) http.HandlerFunc { /* */ }
func handleSnapshotArchive(deps Dependencies) http.HandlerFunc { /* */ }
```

- [ ] **Step 4: Register routes**

In `internal/api/http/operational.go`, add inside `NewOperationalHandler`:

```go
mux.HandleFunc("POST /api/snapshots", handleSnapshotCreate(deps))
mux.HandleFunc("GET /api/snapshots/{snapshot_key}", handleSnapshotShow(deps))
mux.HandleFunc("GET /api/snapshots", handleSnapshotList(deps))
mux.HandleFunc("GET /api/snapshots/search", handleSnapshotSearch(deps))
mux.HandleFunc("GET /api/snapshots/feed", handleSnapshotFeed(deps))
mux.HandleFunc("POST /api/snapshots/{snapshot_key}/annotations", handleSnapshotAnnotate(deps))
mux.HandleFunc("POST /api/snapshots/{snapshot_key}/archive", handleSnapshotArchive(deps))
```

- [ ] **Step 5: Run narrow tests and confirm pass**

```bash
cd /home/orchestrator/odin-os && go test ./internal/api/http -run TestSnapshot -v
```

Expected: PASS.

- [ ] **Step 6: Run broader HTTP tests**

```bash
cd /home/orchestrator/odin-os && go test ./internal/api/http -v
```

Expected: PASS.

- [ ] **Step 7: Commit**

```bash
cd /home/orchestrator/odin-os && git add internal/api/http/snapshots.go internal/api/http/snapshots_test.go internal/api/http/operational.go
cd /home/orchestrator/odin-os && git commit -m "feat: snapshot HTTP API — CRUD, search, feed, annotate, archive"
```

---

## Task 5: Automatic Integration Hooks

**Purpose:** Wire automatic snapshot creation into existing lifecycle events so snapshots are captured without operator effort.

**Files:**
- Modify: `internal/app/lifecycle/review_pull_request.go`
- Modify: `internal/runtime/approvals/service.go`
- Modify: `internal/runtime/runs/service.go`
- Create: `tests/integration/snapshot_automatic_test.go`

**Acceptance Criteria:**
- [ ] PR review state transition creates a snapshot.
- [ ] Approval resolution creates a snapshot.
- [ ] Run completion creates a snapshot.
- [ ] Integration test proves automatic snapshot creation.

- [ ] **Step 1: Write failing integration test**

Create `tests/integration/snapshot_automatic_test.go`:

```go
func TestAutomaticSnapshotOnPRReviewAccept(t *testing.T) {
    // Seed a PR handoff
    // Run the review accept flow
    // Assert a snapshot exists with object_type=pull_request
}
```

- [ ] **Step 2: Run narrow test and confirm failure**

```bash
cd /home/orchestrator/odin-os && go test ./tests/integration -run TestAutomaticSnapshotOnPRReviewAccept -v
```

Expected: FAIL because hooks not yet wired.

- [ ] **Step 3: Hook PR review transitions**

In `internal/app/lifecycle/review_pull_request.go`, after the review state is updated (around line 95-115), add:

```go
recorder := snapshots.Recorder{Store: app.Store}
_, snapErr := recorder.Record(ctx, snapshots.CreateParams{
    WorkspaceID:  /* from project/workspace lookup */,
    InitiativeID: /* if project maps to initiative */,
    Scope:        "initiative",
    ScopeKey:     projectScope,
    ObjectType:   "pull_request",
    ObjectID:     handoff.ID,
    ObjectKey:    fmt.Sprintf("pull-request-%d", handoff.ID),
    Kind:         "automatic",
    TriggeredBy:  "pull_request_review_transition",
    Summary:      fmt.Sprintf("PR %d review state changed to %s", handoff.Number, status),
    StateJSON:    /* marshal handoff + results */,
    CapturedAt:   time.Now().UTC(),
})
if snapErr != nil {
    // Log as incident but do not fail the core operation
    fmt.Fprintf(stdout, "snapshot_warning=%s\n", snapErr.Error())
}
```

- [ ] **Step 4: Hook approval resolutions**

In `internal/runtime/approvals/service.go`, in `Resolve`, after the approval is resolved and task status updated (around line 165-190), add:

```go
recorder := snapshots.Recorder{Store: service.Store}
_, snapErr := recorder.Record(ctx, snapshots.CreateParams{
    WorkspaceID:  detail.Task.WorkspaceID, // or lookup
    Scope:        "initiative",
    ScopeKey:     detail.Task.Scope,
    ObjectType:   "approval",
    ObjectID:     approval.ID,
    ObjectKey:    fmt.Sprintf("approval-%d", approval.ID),
    Kind:         "automatic",
    TriggeredBy:  "approval_resolved",
    Summary:      fmt.Sprintf("Approval %d resolved as %s", approval.ID, status),
    Decision: &snapshots.DecisionInput{
        DecisionType: action,
        Outcome:      status,
        Reasoning:    params.Reason,
        Actor:        params.DecisionBy,
    },
    CapturedAt: time.Now().UTC(),
})
if snapErr != nil {
    // Log incident, do not fail core operation
}
```

Note: Approval service may need workspace ID lookup; add a lightweight query if necessary.

- [ ] **Step 5: Hook run completions**

In `internal/runtime/runs/service.go`, in `Complete`, after `FinishRun` and `UpdateTaskStatus` succeed (around line 551-568), add:

```go
recorder := snapshots.Recorder{Store: service.Store}
_, snapErr := recorder.Record(ctx, snapshots.CreateParams{
    Scope:      "initiative",
    ScopeKey:   /* from task lookup */,
    ObjectType: "run_attempt",
    ObjectID:   run.ID,
    ObjectKey:  fmt.Sprintf("run-%d", run.ID),
    Kind:       "automatic",
    TriggeredBy: "run_completed",
    Summary:    fmt.Sprintf("Run %d completed with status %s", run.ID, runStatus),
    StateJSON:  /* marshal run + task context */,
    CapturedAt: time.Now().UTC(),
})
if snapErr != nil {
    // Log incident, do not fail core operation
}
```

- [ ] **Step 6: Run integration test and confirm pass**

```bash
cd /home/orchestrator/odin-os && go test ./tests/integration -run TestAutomaticSnapshotOnPRReviewAccept -v
```

Expected: PASS.

- [ ] **Step 7: Run broader integration tests**

```bash
cd /home/orchestrator/odin-os && go test ./tests/integration -v
```

Expected: PASS (no regressions).

- [ ] **Step 8: Commit**

```bash
cd /home/orchestrator/odin-os && git add internal/app/lifecycle/review_pull_request.go internal/runtime/approvals/service.go internal/runtime/runs/service.go tests/integration/snapshot_automatic_test.go
cd /home/orchestrator/odin-os && git commit -m "feat: automatic snapshot hooks — PR review, approval resolution, run completion"
```

---

## Task 6: Final Verification

**Purpose:** Prove the entire feature works end-to-end and no regressions were introduced.

**Files:** None new.

**Acceptance Criteria:**
- [ ] `go test ./...` passes.
- [ ] `make test` passes.
- [ ] Real `odin` commands can create and show snapshots.

- [ ] **Step 1: Run full unit test suite**

```bash
cd /home/orchestrator/odin-os && go test ./...
```

Expected: All packages pass.

- [ ] **Step 2: Run make test**

```bash
cd /home/orchestrator/odin-os && make test
```

Expected: PASS.

- [ ] **Step 3: Run integration subset**

```bash
cd /home/orchestrator/odin-os && go test ./tests/integration -run TestAutomaticSnapshot -v
```

Expected: PASS.

- [ ] **Step 4: E2E CLI smoke**

Build and run:

```bash
cd /home/orchestrator/odin-os && go build -o bin/odin ./cmd/odin
```

Then verify help text includes snapshot commands (or verify via REPL):

```bash
cd /home/orchestrator/odin-os && echo "/snapshot list" | ./bin/odin repl
```

Expected: Command is recognized and executes (may return empty list, which is fine).

- [ ] **Step 5: Commit any fixes**

If any fixes were needed, commit them atomically.

---

## Final Verification

Run:

```bash
cd /home/orchestrator/odin-os && go test ./...
cd /home/orchestrator/odin-os && make test
cd /home/orchestrator/odin-os && go test ./tests/integration -run TestAutomaticSnapshot -v
```

Expected:

```text
All commands pass.
```

---

## Rollout Notes

- Database migration `0052_snapshots.sql` runs automatically on next `odin` startup via existing migration framework.
- No feature flags required; the new CLI commands and HTTP routes are additive.
- No external service dependencies.
- Rollback: revert commits and run `odin` migration down if supported; otherwise manually drop snapshot tables. The feature is purely additive so rollback is low risk.
