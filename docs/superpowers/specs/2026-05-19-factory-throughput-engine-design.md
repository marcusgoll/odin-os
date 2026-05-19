# Factory Throughput Engine Design

Date: 2026-05-19
Status: approved design
Repo: odin-os
Depends on: 2026-05-18-software-factory-lane-design.md

## Summary

The Software Factory Lane (v1) automates the managed-project SDLC for a single work item from intake through merge. It is a thin delivery profile over Odin's existing Work Items, Run Attempts, delegations, and review surfaces.

The Factory Throughput Engine (Phase 1) scales this lane from a single sequential pipeline to a true factory floor: **multiple work items flowing in parallel through stage-bounded lanes**, with auto-pull from approved intake, event-driven advancement, capacity governance, and a reconciliation safety net. It remains a thin profile — no second runtime authority, no hidden worker queue, no provider-specific swarm path.

Phase 1 keeps a single generic lane. Phase 2 (Lane Specialization) will inject differentiated lane types (hotfix, feature, refactor, dependency update) into the same engine via the Stage Registry hooks, without rewriting the core.

## Goals

- Enable parallel factory runs: multiple approved work items in flight simultaneously.
- Auto-pull approved intake items into the factory queue without per-item operator action.
- Govern concurrency per stage (`max_active_delegations`) rather than globally.
- Leverage existing Odin runtime primitives: Work Items, Delegations, Supervision, and the event system.
- Provide a config-driven Stage Registry that Phase 2 can extend for lane specialization.
- Fail closed on event loss, capacity overload, or ambiguous state — never drop work or run unbounded.
- Add a Reconciler safety net to heal missed events and stuck runs.
- Expose operator override points: pause, retry, abort, and manual promote.

## Non-Goals

- No new runtime authority or factory-run queue separate from Work Items and Delegations.
- No autonomous production deployment — merge-when-green remains the autonomy boundary.
- No lane specialization in Phase 1 (that is Phase 2).
- No multi-project orchestration in Phase 1 (that is Phase 3).
- No factory floor dashboard / real-time UI in Phase 1 (that is Phase 4).
- No full event sourcing — events are audit logs and triggers, not the sole source of truth.

## Existing Odin Surfaces Reused

- `Work Item` as the durable unit of governed factory work.
- `Delegation` as the agent work unit tracked by the Capacity Governor.
- `Run Attempt` for execution proof within each stage.
- `Intake Item` and reviewed intake promotion as the auto-pull source.
- `Approval Request` for high-risk, destructive, or policy operations.
- Supervision and companion delegation records for bounded child work.
- `odin factory start`, `odin factory status`, `odin factory promote-intake`, `odin factory merge-gate` as existing CLI surfaces.
- SQLite as the runtime authority — all factory state lives in the same database.

## Architecture

The Throughput Engine is a new runtime service (`internal/runtime/factoryengine`) that sits between the Intake Queue and the existing Odin Runtime. It is a **scheduling and admission layer**, not a new execution framework.

A **Factory Run** is a state machine attached to a Work Item. It advances through stages by creating Delegations and waiting for their completion. The engine enforces per-stage concurrency limits and auto-pulls new work when capacity is available.

### Core Design Principles

1. **Thin layer:** The engine schedules over existing Work Items and Delegations. No second queue.
2. **Stage concurrency:** Each stage has `max_active_delegations`. The scheduler only admits work when capacity is available.
3. **Event-driven:** Delegation completion triggers stage advancement. No polling for agent results.
4. **Hooks for Phase 2:** Stage Registry defines stage sequences and limits via config. Future lane types plug in without core changes.
5. **Fails closed:** On ambiguity, event loss, or capacity overload, the factory pauses — never drops work or runs unbounded.

## Components

### Intake Connector

Monitors the approved intake queue on a timer. When a new approved Intake Item appears that is not already associated with a Factory Run, it creates a Factory Run in `queued` status with `current_stage = 'queued'`.

The connector respects backpressure: if queue depth exceeds a configurable threshold, it pauses auto-pull until the factory catches up.

### Scheduler

Owns the main event loop. Evaluates Factory Runs that are ready to advance (`status = 'queued'` or `status = 'waiting'`), ordered by `created_at`.

For each ready run:
1. Looks up the next stage in the Stage Registry for the run's `lane_type`.
2. Asks the Capacity Governor for admission.
3. If admitted: transitions run to `active`, creates a `factory_delegations` record, and creates the actual Delegation via the runtime.
4. If deferred: run stays `waiting`.

The Scheduler also handles:
- **Auto-advance:** On delegation completion, if `auto_advance = true`, evaluates the next stage immediately.
- **Retry:** If a delegation fails and `retry_count < max_retries`, re-creates the delegation with backoff.
- **Closeout:** When no next stage exists, marks the run `closed`.

### Capacity Governor

Tracks active delegations per stage. Admission is a simple query:

```sql
SELECT COUNT(*) FROM factory_delegations
WHERE stage = ? AND completed_at IS NULL
```

If count < `factory_stages.max_active` for that stage, the Governor returns `admit`. Otherwise, `defer`.

The Governor is intentionally simple for Phase 1. Phase 2 may extend it with per-lane pools, priority weights, or resource budgets.

### Stage Registry

Config-driven SQLite table (`factory_stages`) that defines:
- `lane_type`: the lane identifier (`'generic'` in Phase 1).
- `stage_name`: the stage identifier.
- `sequence_order`: position in the lane.
- `max_active`: concurrency ceiling.
- `delegation_template_id`: which registry skill/workflow template to use for this stage.
- `auto_advance`: whether to proceed automatically on success.
- `retry_policy`: JSON with `max_retries` and `backoff` strategy.

Phase 1 seeds the generic lane with the standard SDLC stages. Phase 2 will add new `lane_type` rows without touching the scheduler.

### Event Router

Listens for delegation completion events from the runtime. On completion:
1. Updates the matching `factory_delegations` record with `completed_at` and `outcome`.
2. Notifies the Scheduler to re-evaluate the owning Factory Run.

The Router is idempotent — duplicate completion events are safe to reprocess.

### Reconciler

Periodic safety sweep (every 5 minutes) that scans for:
- Runs with `status != 'closed'` and `updated_at` older than a threshold.
- Active delegations whose runtime status is `completed` but whose `factory_delegations.completed_at` is NULL.

On detection:
- Emits a synthetic completion event to heal the run.
- Logs a `reconciler_heal` event to `factory_events` for observability.
- If the delegation is genuinely stuck (not completed in runtime), marks it failed and triggers normal failure handling.

## Data Model

### `factory_runs`

State machine per work item.

| Column | Type | Constraints |
|--------|------|-------------|
| `id` | INTEGER | PRIMARY KEY |
| `work_item_id` | INTEGER | NOT NULL, UNIQUE, refs `work_items(id)` |
| `lane_type` | TEXT | NOT NULL DEFAULT `'generic'` |
| `current_stage` | TEXT | NOT NULL |
| `status` | TEXT | `queued` \| `active` \| `waiting` \| `failed` \| `closed` |
| `created_at` | DATETIME | |
| `updated_at` | DATETIME | |
| `completed_at` | DATETIME | NULL until closed |
| `retry_count` | INTEGER | DEFAULT 0 |

### `factory_stages`

Registry of stage definitions (config-driven, hook for Phase 2).

| Column | Type | Constraints |
|--------|------|-------------|
| `lane_type` | TEXT | PK part 1 |
| `stage_name` | TEXT | PK part 2 |
| `sequence_order` | INTEGER | NOT NULL |
| `max_active` | INTEGER | NOT NULL DEFAULT 1 |
| `delegation_template_id` | TEXT | refs registry template |
| `auto_advance` | BOOLEAN | DEFAULT true |
| `retry_policy` | TEXT | JSON |

### `factory_delegations`

Junction tracking run ↔ delegation lifecycle.

| Column | Type | Constraints |
|--------|------|-------------|
| `id` | INTEGER | PRIMARY KEY |
| `factory_run_id` | INTEGER | NOT NULL, refs `factory_runs(id)` |
| `stage` | TEXT | NOT NULL (denormalized for capacity queries) |
| `delegation_id` | INTEGER | refs `delegations(id)` |
| `started_at` | DATETIME | |
| `completed_at` | DATETIME | NULL until done |
| `outcome` | TEXT | `success` \| `failure` \| `timeout` |

### `factory_events`

Simplified audit log (not full event sourcing).

| Column | Type | Constraints |
|--------|------|-------------|
| `id` | INTEGER | PRIMARY KEY |
| `factory_run_id` | INTEGER | NOT NULL, refs `factory_runs(id)` |
| `event_type` | TEXT | NOT NULL |
| `payload` | TEXT | JSON |
| `occurred_at` | DATETIME | |
| `processed_at` | DATETIME | NULL until handled |

Event types: `stage_admitted`, `delegation_created`, `delegation_completed`, `run_closed`, `reconciler_heal`.

## Data Flow

### Auto-Pull

1. Intake Connector polls approved intake items.
2. For each new item: `INSERT INTO factory_runs (work_item_id, current_stage, status) VALUES (?, 'queued', 'queued')`.

### Stage Admission

3. Scheduler selects runs with `status = 'queued'` or `status = 'waiting'`, ordered by `created_at`.
4. For each run, looks up next stage in `factory_stages` for `lane_type = 'generic'`.
5. Asks Capacity Governor: `SELECT COUNT(*) FROM factory_delegations WHERE stage = ? AND completed_at IS NULL`.
6. If count < `max_active`:
   - `UPDATE factory_runs SET current_stage = ?, status = 'active', updated_at = NOW()`.
   - `INSERT INTO factory_delegations (factory_run_id, stage, started_at)`.
   - Creates Delegation via existing runtime.
7. If count >= `max_active`: run stays `waiting`.

### Delegation Completion

8. Runtime completes Delegation → emits completion event.
9. Event Router updates `factory_delegations` and notifies Scheduler.
10. If `auto_advance = true`, Scheduler looks up next stage and loops to step 4.
11. If no next stage: `UPDATE factory_runs SET status = 'closed', completed_at = NOW()`.

### Safety Net

12. Reconciler scans every 5 minutes for stale runs.
13. Cross-checks runtime delegation status.
14. Heals missed events or marks genuinely stuck delegations as failed.

## Error Handling

### Stage Failure
- If `retry_count < max_retries`: Scheduler increments count and re-creates delegation with backoff.
- If retries exhausted: run moves to `failed`. Lane auto-pauses (configurable). Operator alerted via review queue.

### Event Loss / Missed Completion
- Reconciler detects runs stuck longer than threshold.
- Heals by synthetic event if runtime says delegation is done.
- Logs `reconciler_heal` to `factory_events`.

### Capacity Overload
- If queue depth exceeds threshold, emit backpressure alert.
- Intake Connector pauses auto-pull until queue drains.
- Existing runs are never dropped or reordered.

### Circuit Breaker
- Track per-stage failure rate over 10-minute rolling window.
- If rate exceeds 50%, trip the stage: stop admitting new work.
- Requires operator intervention to reset.

### Human Override
- `odin factory pause` — halt all auto-advance globally.
- `odin factory resume` — resume auto-advance.
- `odin factory retry <run-id>` — manually retry a failed run.
- `odin factory abort <run-id>` — eject a run without completing.
- `odin factory promote <work-item-id>` — manually pull an item bypassing auto-pull.

### Fails-Closed Guarantee
- All state transitions inside SQLite transactions.
- Idempotent event handlers.
- On ambiguity: pause the run and alert. Never guess.

## CLI Surface

Extend existing `odin factory` commands:

- `odin factory status` — show runs grouped by stage, with counts and oldest wait time.
- `odin factory status <run-id>` — detail view of a single run.
- `odin factory pause` — pause auto-advance globally.
- `odin factory resume` — resume auto-advance.
- `odin factory retry <run-id>` — retry a failed run.
- `odin factory abort <run-id>` — abort a run.

## Testing Strategy

| Level | Focus |
|-------|-------|
| **Unit** | Capacity Governor admission logic; Stage Registry sequence resolution; Scheduler state transitions; Reconciler heal detection. |
| **Integration** | Full pipeline with mock delegations; auto-pull from mock intake; event routing end-to-end; capacity enforcement under concurrency. |
| **Load** | 100+ simultaneous runs; verify `max_active` never exceeded per stage; measure queue→active latency; race-condition detection. |
| **Failure Injection** | Drop random completion events → Reconciler heals; exhaust retries → run fails; simulate API rate limit → backpressure triggers. |
| **CLI** | `odin factory status` reflects live stage counts; `pause/resume` gates auto-advance; `retry/abort` manual overrides work. |

## Migration Path

The existing Software Factory Lane (v1) uses explicit operator commands per work item. The Throughput Engine is additive:

1. Deploy new tables.
2. Seed `factory_stages` with the generic lane.
3. Existing `odin factory start` and `odin factory promote-intake` create `factory_runs` records.
4. The Scheduler begins advancing them automatically.
5. Operator can still use explicit commands; they are now just one entry path into the engine.

## Open Questions for Phase 2

- Should lane types share a global delegation pool or have isolated pools?
- How do cross-project dependencies affect scheduling priority?
- What is the operator alert channel when the factory pauses or trips a circuit breaker?
