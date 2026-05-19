# Snapshots Design

**Date:** 2026-05-19  
**Status:** Approved for implementation planning  
**Approach:** Hybrid — Materialized Views over Canonical Events

## 1. Purpose

Snapshots make every PR (and eventually every governed object) fully traceable. Sessions, decisions, and context become indexed knowledge that the team builds on.

A Snapshot is a durable, immutable point-in-time capture of an object's state, decisions, and context. Snapshots support layered views (state freeze, decision journal, timeline), hybrid creation (automatic on lifecycle events plus manual bookmarking), and rich retrieval (structured search, full-text search, and a browsable feed).

## 2. Goals

- Traceability: any operator can reconstruct what an object looked like, who decided what, and why.
- Knowledge accumulation: snapshots are searchable and promotable to durable memory.
- General framework: PRs are the first consumer, but the mechanism works for Work Items, Run Attempts, and future object types.
- Minimal intrusion: snapshots extend existing services and stores, not replace them.

## 3. Non-Goals

- Replacing the existing event store (`runtime_events`). Snapshots complement it; they do not subsume it.
- Real-time streaming or pub/sub. v1 is request/response and polling.
- Semantic / vector search. v1 uses SQLite FTS5 and structured filtering.
- Automatic retention enforcement. v1 keeps everything; a future follow-up can add archival policies.

## 4. Domain Language

| Term | Definition |
|------|------------|
| **Snapshot** | A durable, immutable point-in-time capture of an object's state, decisions, and context. Belongs to a Workspace and optionally an Initiative. |
| **SnapshotEvent** | The canonical append-only event. All snapshot data originates as an event. |
| **SnapshotState** | Materialized JSON blob of the object's state at capture time, derived from `state_captured` events. |
| **SnapshotDecision** | Materialized decision journal entry, derived from `decision_recorded` events. |
| **SnapshotAnnotation** | An operator or agent note attached to a snapshot after creation. The only post-create mutable surface. |
| **SnapshotFeed** | A chronological, filterable list of snapshots for browsing. |

**Scope Format:**
- `scope` is a classifier: `"workspace"` or `"initiative"`, reflecting the narrowest applicable scope.
- `scope_key` is the corresponding workspace or initiative key, denormalized for fast filtering.

**Object Type Registry (v1):**
- `pull_request`
- `work_item`
- `run_attempt`

New object types may be added by extending the registry and the caller integration points.

## 5. Architecture

Snapshots use Approach C: **Materialized Views over Canonical Events**.

- Canonical truth lives in `snapshot_events` (append-only).
- Fast reads are served by eagerly materialized tables: `snapshot_states`, `snapshot_decisions`.
- Full-text search is served by an FTS5 virtual table: `snapshot_search`.
- The feed is served by querying `snapshots` directly with filters and cursor pagination.
- If materialized tables drift, they can be rebuilt by replaying events.

## 6. Data Model

### 6.1 snapshots

Aggregate root. One row per snapshot.

```sql
CREATE TABLE IF NOT EXISTS snapshots (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  snapshot_key TEXT NOT NULL UNIQUE,
  workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
  initiative_id INTEGER REFERENCES initiatives(id) ON DELETE SET NULL,
  scope TEXT NOT NULL,
  scope_key TEXT NOT NULL DEFAULT '',
  object_type TEXT NOT NULL,
  object_id INTEGER NOT NULL,
  object_key TEXT NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('automatic', 'manual')),
  triggered_by TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived')),
  summary TEXT NOT NULL DEFAULT '',
  captured_at TEXT NOT NULL,
  created_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX IF NOT EXISTS idx_snapshots_scope ON snapshots(scope, scope_key);
CREATE INDEX IF NOT EXISTS idx_snapshots_object ON snapshots(object_type, object_id);
CREATE INDEX IF NOT EXISTS idx_snapshots_captured_at ON snapshots(captured_at);
CREATE INDEX IF NOT EXISTS idx_snapshots_workspace_initiative ON snapshots(workspace_id, initiative_id, captured_at);
```

### 6.2 snapshot_events

Canonical event stream. Append-only.

```sql
CREATE TABLE IF NOT EXISTS snapshot_events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  snapshot_id INTEGER NOT NULL REFERENCES snapshots(id) ON DELETE CASCADE,
  event_type TEXT NOT NULL CHECK (event_type IN ('state_captured', 'decision_recorded', 'context_attached', 'annotation_added', 'milestone_marked')),
  actor TEXT NOT NULL,
  payload_json TEXT NOT NULL DEFAULT '{}',
  occurred_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_snapshot_events_snapshot ON snapshot_events(snapshot_id, occurred_at);
```

### 6.3 snapshot_states

Materialized state blob.

```sql
CREATE TABLE IF NOT EXISTS snapshot_states (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  snapshot_id INTEGER NOT NULL UNIQUE REFERENCES snapshots(id) ON DELETE CASCADE,
  state_json TEXT NOT NULL,
  state_hash TEXT NOT NULL,
  captured_at TEXT NOT NULL
);
```

### 6.4 snapshot_decisions

Materialized decision journal.

```sql
CREATE TABLE IF NOT EXISTS snapshot_decisions (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  snapshot_id INTEGER NOT NULL REFERENCES snapshots(id) ON DELETE CASCADE,
  decision_type TEXT NOT NULL,
  outcome TEXT NOT NULL,
  reasoning TEXT NOT NULL DEFAULT '',
  actor TEXT NOT NULL,
  decided_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_snapshot_decisions_snapshot ON snapshot_decisions(snapshot_id, decided_at);
```

### 6.5 snapshot_annotations

Post-hoc notes and tags.

```sql
CREATE TABLE IF NOT EXISTS snapshot_annotations (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  snapshot_id INTEGER NOT NULL REFERENCES snapshots(id) ON DELETE CASCADE,
  annotation_type TEXT NOT NULL CHECK (annotation_type IN ('note', 'tag', 'milestone')),
  content TEXT NOT NULL,
  actor TEXT NOT NULL,
  created_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX IF NOT EXISTS idx_snapshot_annotations_snapshot ON snapshot_annotations(snapshot_id);
```

### 6.6 snapshot_search (FTS5)

Full-text search index.

```sql
CREATE VIRTUAL TABLE IF NOT EXISTS snapshot_search USING fts5(
  content,
  snapshot_id UNINDEXED,
  tokenize='porter'
);
```

## 7. Event Payload Schemas

### state_captured

```json
{
  "state_json": "{...}",
  "state_schema_version": "1",
  "source": "pull_request_handoff"
}
```

### decision_recorded

```json
{
  "decision_type": "approve",
  "outcome": "accepted",
  "reasoning": "All review roles passed; tests green.",
  "prior_state": "review_required"
}
```

### context_attached

```json
{
  "context_type": "run_attempt",
  "context_id": 42,
  "context_summary": "Run 42 completed with green tests."
}
```

### annotation_added

```json
{
  "annotation_type": "note",
  "content": "This was the turning point."
}
```

### milestone_marked

```json
{
  "milestone": "spec_approved",
  "description": "Specification approved by operator."
}
```

## 8. Lifecycle & Creation

### 8.1 Automatic Snapshots

Automatic snapshots are triggered by existing service layers. A `SnapshotRecorder` helper is called directly from:

- `lifecycle.runPullRequestReview` — on PR review state transition.
- `runtime/approvals.Service` — on approval resolution (approved / denied / expired).
- `runtime/runs.Service` — on run attempt terminal status (`completed`, `failed`).
- `runtime/workitems.Service` — on work item status change.

The caller provides:
- `object_type`, `object_id`, `object_key`
- `workspace_id`, `initiative_id`, `scope`
- `state_json` (optional for state captures)
- `decision` struct (optional for decision recordings)
- `triggering_event` string

`SnapshotRecorder`:
1. Creates a `snapshot` row with `kind = 'automatic'`.
2. Writes the appropriate `snapshot_events` row(s).
3. Eagerly materializes `snapshot_states` or `snapshot_decisions`.
4. Updates `snapshot_search` FTS index.
5. Emits a `runtimeevents.Record` with type `snapshot.created`.

### 8.2 Manual Snapshots

Operators or agents create manual snapshots via CLI or HTTP API.

- `kind = 'manual'`
- `triggered_by = 'operator'` or the agent's companion key.
- The caller provides `summary` and optionally `state_json`.
- Manual snapshots are useful for bookmarking architecturally significant moments that automatic rules miss.

### 8.3 Immutability Guarantee

- `snapshot_events` is append-only. No UPDATE or DELETE.
- `snapshot_states` and `snapshot_decisions` are rebuilt from events, never edited in place.
- The only mutable surfaces are `snapshot_annotations` (add-only) and `snapshots.status` (soft-delete to `archived`).
- `state_hash` on `snapshot_states` allows integrity verification.

## 9. Layered Views

### 9.1 Point-in-Time State

Reads from `snapshot_states`. Returns the materialized `state_json` for the snapshot. If the materialized row is missing or corrupt, the system can replay the latest `state_captured` event to rebuild it.

### 9.2 Decision Journal

Reads from `snapshot_decisions`. Returns all decision entries for the snapshot, ordered by `decided_at` ascending. Each entry shows who decided, what they decided, and why.

### 9.3 Traceable Timeline

Reads from `snapshot_events`. Returns all events for the snapshot, ordered by `occurred_at` ascending. This is the raw event stream and the rebuild source of truth.

## 10. Operator Surface

### 10.1 CLI

```
# Create a manual snapshot
odin snapshot create --object-type <type> --object-id <id> \
  --summary "Before auth refactor" --kind manual

# Show snapshot with all layers
odin snapshot show <snapshot-key>

# List snapshots with filters
odin snapshot list --object-type pull_request --initiative <key> \
  --kind automatic --limit 20

# Full-text search
odin snapshot search "auth refactor"

# Browsable feed
odin snapshot feed --limit 20 --initiative <key>

# Annotate a snapshot
odin snapshot annotate <snapshot-key> --type note \
  --content "This was the turning point"

# Archive (soft-delete)
odin snapshot archive <snapshot-key>
```

### 10.2 HTTP API

| Method | Path | Description |
|--------|------|-------------|
| POST | `/api/snapshots` | Create manual snapshot |
| GET | `/api/snapshots/:key` | Show snapshot with layers |
| GET | `/api/snapshots` | List with filters |
| GET | `/api/snapshots/search` | Full-text search |
| GET | `/api/snapshots/feed` | Browsable feed |
| POST | `/api/snapshots/:key/annotations` | Add annotation |
| POST | `/api/snapshots/:key/archive` | Archive snapshot |

#### Query Parameters for List

- `object_type`
- `object_id`
- `initiative_key`
- `kind`
- `status`
- `limit` (default 20, max 100)
- `cursor` (pagination)

#### Query Parameters for Search

- `q` (required)
- `object_type` (optional)
- `initiative_key` (optional)
- `limit` (default 20, max 100)

#### Query Parameters for Feed

- `initiative_key` (optional)
- `limit` (default 20, max 100)
- `cursor` (optional, timestamp-based pagination)

## 11. Integration with Existing Systems

### 11.1 Pull Request Handoffs

`lifecycle.runPullRequestReview` calls `SnapshotRecorder` on every review state transition. The captured state includes the full `PullRequestHandoff` row and linked `PullRequestReviewResult` rows.

### 11.2 Work Items & Run Attempts

`runtime/workitems.Service` and `runtime/runs.Service` call `SnapshotRecorder` on terminal status changes. Work item snapshots capture the task row; run snapshots capture the run row plus latest event context.

### 11.3 Approvals

`runtime/approvals.Service` calls `SnapshotRecorder` on resolution. The decision is recorded as a `decision_recorded` event with `decision_type` derived from the approval outcome.

### 11.4 Memory

Accepted snapshots can be promoted to durable memory entries via an explicit operator action:

```
odin snapshot promote-to-memory <snapshot-key>
```

This creates a `memory_entries` row with:
- `entry_type = 'summary'`
- `retention_class = 'durable'`
- `visibility_scope = 'initiative'` (or narrower if appropriate)
- `content` derived from the snapshot summary and state JSON.

### 11.5 Knowledge / ContextPack

`knowledge.Service.BuildContextPack` can optionally include the latest snapshot for a task as a `ContextItem` with `kind = 'snapshot'`. This gives agents historical context when reasoning about a work item.

### 11.6 Events / Observability

Snapshot creation emits a `runtimeevents.Record` with:
- `type = 'snapshot.created'`
- `scope =` the snapshot's scope
- `payload` containing `snapshot_key`, `object_type`, `object_id`, `kind`.

This ensures snapshots appear in the existing activity log and operator dashboard.

## 12. Security & Scope

- Snapshots inherit their workspace/initiative scope from the target object.
- Queries are scoped: operators see snapshots for their current workspace and any initiative they have access to.
- No cross-workspace snapshot visibility.
- `snapshot_states.state_json` may contain sensitive data. Existing scope and approval policies apply; snapshots do not bypass object-level access controls.
- The HTTP API enforces the same scope resolution as other Odin API endpoints.

## 13. Retention

v1 does not enforce automatic retention deletion. All snapshots are kept.

For future reference, the intended retention classes are:

| Object Type | Retention Class | Rationale |
|-------------|-----------------|-----------|
| Pull Request Handoff | `durable` | Governance audit trail |
| Work Item (completed) | `durable` | Project history |
| Work Item (active) | `working` | Active context |
| Run Attempt | `episodic` unless approval/decision involved | Most runs are ephemeral |

A future follow-up may add an automatic cleanup task that archives old `episodic` snapshots.

## 14. Testing Strategy

- Unit tests for `SnapshotRecorder` logic (event writing, materialization, FTS update).
- Unit tests for each CLI command (happy path, scope filtering, pagination).
- Unit tests for HTTP API handlers (auth, validation, search).
- Integration tests: create a PR handoff, transition its state, verify a snapshot was created automatically.
- Integrity test: corrupt a `snapshot_states` row, verify rebuild from events works.

## 15. Risks & Mitigations

| Risk | Mitigation |
|------|------------|
| Storage bloat from frequent automatic snapshots | v1 keeps everything; future retention policy will address this. Automatic triggers are limited to terminal/terminal-like transitions only. |
| Sensitive data in `state_json` blobs | Scope inheritance ensures snapshots respect the same access controls as their target objects. |
| FTS5 not available in all SQLite builds | Verify at startup; degrade gracefully to structured search only if FTS5 is unavailable. |
| Event stream rebuild performance | Materialized tables are eagerly updated; rebuild is a recovery path, not a hot path. |
| Service layer coupling | `SnapshotRecorder` is a thin, optional helper. Services call it at the end of their transaction; if it fails, the core operation still succeeds and the failure is logged as an incident. |

## 16. Future Work (Out of Scope for v1)

- Semantic / vector search over snapshot content.
- Automatic retention enforcement and archival policies.
- Scheduled snapshots (e.g., nightly capture of initiative health).
- Snapshot comparison / diff view between two point-in-time states.
- Cross-initiative snapshot search.
- Snapshot export (PDF, Markdown bundle).
