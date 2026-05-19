# Autonomous Execution (Autopilot)

## Purpose

Autopilot provides autonomous goal execution for odin-os. An operator defines a high-level objective; autopilot plans the work, dispatches child tasks, monitors completion, and replans on failure — all without manual intervention.

## Architecture

Autopilot reuses the existing `tasks` table with `work_kind = "autonomous_goal"`. Each goal tracks its full lifecycle state in `tasks.artifacts_json` as an `AutonomousGoalArtifact`.

### State machine

```
queued → planning → plan_review → running → monitoring → completed
                          ↑                            ↓
                          └────────────────────── replanning
```

States:
- **queued** — waiting for first tick
- **planning** — planner generates slices and verification commands
- **plan_review** — security review approves or rejects the plan
- **running** — child tasks dispatched to the job queue
- **monitoring** — monitor polls child task completion
- **replanning** — a child failed; planner generates a revised plan
- **completed** — all child tasks succeeded
- **failed** — max replan count exceeded
- **aborted** — guardrail triggered (destructive command, credential leak, infinite loop)

### Guardrails

Autopilot aborts a goal if any of these are detected:

1. **Destructive commands** — plan contains `rm`, `drop`, or `truncate`
2. **Credential exposure** — plan contains 20+ character alphanumeric strings matching `[A-Z0-9]{20,}`
3. **Infinite loop** — the same plan hash is generated twice across replans

### v1 limitations

- Only the `direct_work` planning strategy is supported
- Security reviewer is a stub (always approves)
- `pause` / `resume` operate on a transient service instance; the `odin serve` loop has its own independent pause state

## CLI usage

### Start a goal

```bash
odin autopilot start --project <project-key> --objective "<objective-text>"
```

Example:
```bash
odin autopilot start --project odin-core --objective "Build autonomous worker shim"
```

Output:
```
goal=autopilot-1779209639382009074 status=queued objective="Build autonomous worker shim" project=odin-core
```

Add `--json` for machine-readable output.

### Check status

```bash
odin autopilot status --goal <goal-key>
```

Example:
```bash
odin autopilot status --goal autopilot-1779209639382009074
```

Output:
```
goal=autopilot-1779209639382009074 status=queued objective="Build autonomous worker shim" strategy= replan_count=0/3
```

Add `--json` for full artifact details.

### Pause and resume

```bash
odin autopilot pause --goal <goal-key>
odin autopilot resume --goal <goal-key>
```

These validate the goal exists and then pause/resume the autopilot tick service. In v1 they affect a transient service instance.

## Serve integration

When running `odin serve`, autopilot is active with a **5-second tick interval**. The loop is started alongside the existing scheduler, goal, task, self-heal, lease, health, and follow-up loops.

Goals created via `odin autopilot start` are picked up automatically by the serve loop on the next tick.

## Testing

Run the autopilot test suites:

```bash
go test ./internal/runtime/autopilot/... -v
go test ./internal/cli/commands/... -v -run Autopilot
```

## Event types

Autopilot emits the following runtime events:

- `autopilot.goal_created`
- `autopilot.plan_generated`
- `autopilot.security_review_approved`
- `autopilot.security_review_rejected`
- `autopilot.children_dispatched`
- `autopilot.child_failed`
- `autopilot.replan_triggered`
- `autopilot.completed`
- `autopilot.failed`
- `autopilot.aborted`

## Projections

Autonomous goal counts are included in:

- `ProjectPortfolioView.AutonomousGoalCount`
- `WorkspaceOverviewView.ActiveAutonomousGoals`
