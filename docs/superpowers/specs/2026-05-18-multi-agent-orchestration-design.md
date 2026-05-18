# Multi-Agent Orchestration Design

Date: 2026-05-18
Status: approved for implementation planning by active Codex Goal
Scope: Odin-OS operator-facing orchestration for planner, executor, and reviewer roles

## Audit Summary

Inspected the current Odin-OS repo rules, domain language, work execution contracts, companion swarm contract, planner contract, executor contract, registry agents, delegation runtime, supervision runtime, command surfaces, and existing design specs.

Relevant artifacts inspected:

- `AGENTS.md`
- `CONTEXT.md`
- `docs/contracts/companion-swarm-orchestration.md`
- `docs/contracts/planning-contract.md`
- `docs/contracts/executor-contract.md`
- `docs/contracts/work-execution-state.md`
- `docs/audits/2026-05-14-work-execution-orchestration-architecture-review.md`
- `docs/superpowers/specs/2026-05-10-agent-registry-subagent-delegation-design.md`
- `internal/cli/commands/work.go`
- `internal/cli/commands/companion.go`
- `internal/app/lifecycle/run.go`
- `internal/runtime/delegations/service.go`
- `internal/runtime/delegations/templates.go`
- `internal/runtime/supervision/aggregate.go`
- `internal/runtime/supervision/swarm.go`
- `internal/runtime/jobs/service.go`
- `internal/runtime/projections/projections.go`
- `internal/workers/planner/service.go`
- `registry/agents/portal-delivery-agent.md`
- `registry/agents/project-spec-builder-agent.md`
- `registry/agents/task-splitter-agent.md`
- `registry/agents/final-review-agent.md`
- `registry/agents/subagent-delegation-planner-agent.md`

Observed current state:

- Odin already has durable **Companion**, **Worker**, **Work Item**, **Run Attempt**, delegation, approval, artifact, event, and projection language.
- `odin companion delegate` is the current bounded delegation operator surface.
- `internal/runtime/delegations.Service.RunAgent` already creates a parent Work Item, parent Run Attempt, child delegations, child Work Items, child Run Attempts, checkpoints, artifacts, and retryable child execution.
- Child execution already supports parallel waves through `ChildSpec.Wave` and `runChildWave`.
- `internal/runtime/supervision` already supports swarm materialization, budget constraints, aggregation, and convergence modes including `merge`, `review_gate`, `rank`, and `quorum`.
- `internal/runtime/supervision.AggregateSwarm` already blocks when reviewer output is missing, child artifacts are incomplete, or unresolved risks remain.
- `internal/workers/planner.Service` already prepares bounded planning context from workspace, initiative, companion, memory references, and selected capability cards.
- `registry/agents` already has planning, decomposition, and final review agents, but most are advisory definitions rather than runtime-delegatable profiles.
- `docs/audits/2026-05-14-work-execution-orchestration-architecture-review.md` explicitly warns against introducing a second Work Execution queue, workflow-run table, executor framework, or prompt-agent runtime authority.

## Objective

Add an operator-facing Odin workflow for multi-agent delivery:

1. A planner breaks a problem into a spec and bounded implementation slices.
2. Executor workers implement approved slices in parallel when their write scopes and dependencies allow it.
3. A reviewer validates the completed work against the spec, evidence, and repo-owned proof path.
4. Shipping remains blocked until review, policy, approval, and verification evidence are complete.

The first slice should make the workflow visible and governable through Odin. It should not add a parallel orchestration engine.

## Selected Approach

Add `odin work orchestrate` as a thin operator-facing product flow over existing Odin runtime authority.

This means `odin work orchestrate plan` is an operator entrypoint for creating a
reviewable parent Work Item and plan artifact, not a new runtime authority.
There is no parallel orchestration engine; orchestration truth remains in Work
Items, Run Attempts, delegations, approvals, artifacts, events, and projections.

The command family should compile orchestration into the current substrate:

- parent Work Item
- parent Run Attempt when execution starts
- child delegations
- child Work Items
- child Run Attempts
- delegation artifacts
- approval requests
- review queue rows when needed
- aggregation artifacts
- existing overview/status/agenda projections

`odin work orchestrate` is the operator language for the end-to-end flow. `odin companion delegate`, `internal/runtime/delegations`, and `internal/runtime/supervision` remain the runtime machinery underneath it.

## Why This Approach

`odin companion delegate` is correct as an internal and companion-oriented delegation surface, but the user-facing product concept is work execution: a problem becomes specs, implementation, review, and shipping evidence. Placing the first product flow under `odin work orchestrate` makes the lifecycle discoverable without turning companions into the primary work noun.

The design also respects the existing architectural boundary:

- **Companion** remains the durable AI role.
- **Worker** remains the ephemeral executor of bounded work.
- **Work Item** remains the durable unit of governed work.
- **Run Attempt** remains the concrete execution attempt.
- **Delegation** remains the child-assignment contract.
- **Executor** remains the provider/tool lane selected through the canonical executor contract.

## Command Shape

Initial command family:

```text
odin work orchestrate plan --project <key> --objective <text> [--json]
odin work orchestrate approve --task <plan-id|key> [--json]
odin work orchestrate start --from-plan <plan-id|artifact-ref> [--json]
odin work orchestrate status --task <id|key> [--json]
odin work orchestrate review --task <id|key> [--json]
```

`plan` creates or updates a parent Work Item with `work_kind=orchestration_plan` and stores the immutable plan version in that Work Item's `artifacts_json`. It does not mutate project files or launch executor children.

`approve` appends an approved immutable plan version through the existing Work
Item artifact authority. `start` admits an approved parent orchestration-plan
Work Item and materializes child delegations under it. It must fail closed if
the plan has unresolved write-scope conflicts, missing verification criteria,
missing reviewer role, missing child budgets, or required approvals.

`status` reads existing Work Item, Run Attempt, delegation, approval, and projection state. It must not compute a second status model.

`review` runs or re-runs the reviewer step only when executor children have produced required result artifacts. It uses `review_gate` convergence and blocks shipping when verifier evidence is missing, child results are incomplete, unresolved risks remain, or repo-owned verification is absent.

The final command names may be adjusted during implementation if current CLI ergonomics demand it, but the operator concept should stay under `odin work`.

## Workflow

### 1. Planning

The planner receives:

- resolved scope
- workspace key
- managed project key
- companion key when present
- original objective
- repo context handles
- relevant memory references
- policy and approval context
- available capability cards

The planner outputs an orchestration plan artifact with:

- spec summary
- acceptance criteria
- non-goals
- child implementation slices
- write scopes
- dependency order
- parallel wave assignment
- required executor class or capability hints
- required verification commands
- reviewer instructions
- approval and risk gates
- stop conditions

Planning must not launch child work. If the problem is too vague or too broad, planning returns a clarification or decomposition artifact instead of fake execution certainty.

### 2. Admission

Before `start` creates child work, Odin validates:

- the parent objective has at least two bounded subproblems or an explicit reviewer step
- every child has a bounded role, write scope, expected output, budget, and stop condition
- parallel children have disjoint write scopes or an explicit ordering barrier
- mutation, governance, and destructive intents are carried through the existing execution-intent model
- child authority only narrows the parent authority
- required approvals exist before risky work proceeds
- executor routes are available through the existing executor contract
- repo-owned verification commands are declared before implementation begins
- reviewer output is required before any shipping-ready status is reported

Admission failures should create reviewable or blocked state through existing Work Item, Approval Request, and review surfaces rather than launching partial hidden work.

### 3. Execution

Executor children run as normal delegated Work Items and Run Attempts.

Parallelism uses existing delegation waves:

- Wave 1 may include read-only context, spec hardening, or independent implementation setup.
- Later waves execute implementation slices whose dependencies are satisfied.
- Reviewer work runs after implementation children produce result artifacts, unless the plan explicitly uses a reviewer in an earlier advisory wave.

Each child must emit a structured result artifact containing:

- status
- summary
- evidence references
- changed artifacts or touched scope
- verification evidence
- confidence
- unresolved risks
- proposed next actions
- proposed memory candidates when relevant

Executor children may not recursively spawn new child work in v1.

### 4. Review And Shipping Gate

The reviewer compares the original objective, approved spec, child artifacts, changed files, test evidence, and unproven areas.

Review output must include:

- requirement fit
- missing items
- quality issues
- verification gaps
- security or policy risks
- required fixes
- human review requirement
- final decision: approve, revise, block, or archive

The parent Work Item can become shipping-ready only when:

- all required child result artifacts exist
- review output exists
- unresolved risks are empty or explicitly accepted through an approval path
- repo-owned verification evidence is present
- required approvals are resolved
- aggregation completes without `swarm_results_pending`, `swarm_review_gate_pending_verifier`, `swarm_unresolved_risks`, or budget exhaustion

shipping-ready is a projection over evidence. It is not a new primary Work Item status.

## Reused Components

Implementation should reuse:

- `internal/cli/commands/work.go` for the public `odin work` command family
- `internal/app/lifecycle/run.go` for top-level lifecycle wiring
- `internal/runtime/jobs.Service` for Work Item creation, intent, policy, execution, retry, and evidence
- `internal/runtime/delegations.Service` for parent and child delegation execution
- `internal/runtime/supervision.Service` for planning/materialization support, aggregation, budgets, and convergence
- `internal/runtime/projections` for operator readback
- `internal/workers/planner.Service` for bounded planning context and capability selection
- `internal/executors/contract.TaskSpec` for executor portability
- SQLite `tasks`, `runs`, `delegations`, `delegation_artifacts`, approvals, events, and projection-backed read models
- registry agents for planner, task splitter, project spec builder, final reviewer, and risk reviewer roles where they are useful as authored role definitions
- existing `overview`, `status`, `agenda`, `jobs`, `runs`, `approvals`, `review`, and `companion state` surfaces

## New Components

Add the smallest missing pieces:

- `odin work orchestrate` parser and lifecycle wiring.
- An orchestration plan artifact shape stored on the parent Work Item's existing `artifacts_json`.
- A plan-to-delegation compiler that maps approved child slices into existing delegation child specs.
- A review-gate adapter that routes reviewer output into existing `review_gate` convergence.
- Focused projection fields that let operators see orchestration plan state, child wave state, reviewer state, and shipping gate result through existing readback paths.

Do not add:

- a new orchestration service that owns runtime truth separately from Work Execution
- a new queue
- a new workflow-run table
- a new executor framework
- provider-native swarm runtime authority
- hidden background child work
- a separate shipping-status table

## Data And State

The parent Work Item owns the operator objective and the immutable orchestration plan versions. Child delegations own bounded child assignments. Child Work Items and Run Attempts own execution state. Delegation artifacts own child outputs. Aggregation artifacts own the reconciled review-gate result.

Plan versions should be stored in the parent Work Item's existing `artifacts_json` as `orchestration_plan` artifacts. This avoids a new plan table while keeping the plan attached to the canonical Work Item. Each plan artifact should include enough immutable content to make review auditable:

- objective
- selected project and scope
- plan version
- child slice list
- write scopes
- wave assignments
- required verification
- reviewer criteria
- approvals required
- accepted non-goals
- created_at and source references

If a plan changes after execution starts, Odin should append a new `orchestration_plan` artifact version to the parent Work Item and require re-admission for affected child work.

## Error Handling

Fail closed when:

- the plan is missing or not approved for start
- the planner cannot produce bounded slices
- child write scopes overlap without an ordering barrier
- executor route health is unavailable
- required approval is missing
- mutation requires an isolated worktree and none is available
- a child result artifact is missing or malformed
- reviewer output is missing
- verification evidence is missing
- unresolved risks remain

Failures should be visible through existing blocked Work Item, failed Work Item, approval, review, run, log, and overview paths.

## Security Review

This design touches runners, executors, process execution, worktree policy, approval policy, and command allowlists, so implementation must include a security review section.

Security constraints:

- Child execution may only narrow parent authority.
- Mutation and destructive work must continue through existing execution-intent and approval gates.
- Worker environment allowlists remain mandatory.
- Worktree isolation remains mandatory for mutation lanes that require it.
- Reviewer approval cannot bypass human approval where policy requires human approval.
- Shipping-ready cannot imply merge, publish, deploy, send, spend, or external mutation unless a separate approved command performs that action.

## Testing And Verification

Implementation planning should include:

- parser tests for `odin work orchestrate`
- lifecycle command tests proving the real top-level command routes correctly
- local SQLite tests for plan creation, admission, materialization, and blocked states
- delegation tests proving child waves, child artifacts, and intent propagation
- supervision tests proving `review_gate` blocks without reviewer output and blocks on unresolved risks
- projection tests proving status/readback uses existing Work Item, Run Attempt, delegation, approval, and artifact state
- executor tests with fake adapters for planner, executor, and reviewer roles
- security tests around execution intent, approval requirements, worktree isolation, and worker environment allowlists

Repo-owned proof should include:

```bash
go test ./internal/cli/commands ./internal/app/lifecycle ./internal/runtime/delegations ./internal/runtime/supervision ./internal/runtime/jobs ./internal/runtime/projections ./internal/workers/planner
go test ./...
go vet ./...
go build ./cmd/odin-os
tmp_root="$(mktemp -d)"
ODIN_ROOT="$tmp_root" ./bin/odin work orchestrate plan --project <fixture-project> --objective "..." --json
ODIN_ROOT="$tmp_root" ./bin/odin work orchestrate approve --task <parent-task> --json
ODIN_ROOT="$tmp_root" ./bin/odin work orchestrate start --from-plan <parent-task> --json
ODIN_ROOT="$tmp_root" ./bin/odin work orchestrate status --task <parent-task> --json
```

The final proof command set should be adjusted to the exact fixture and command names chosen in implementation, but real `./bin/odin` proof is required before claiming the feature works.

## Success Criteria

- Operators can start with one objective and get a reviewable plan before execution.
- Approved plans materialize into child Work Items, Run Attempts, delegations, artifacts, approvals, and projections under the parent orchestration-plan Work Item.
- Independent executor slices can run in parallel waves.
- Reviewer output is required before shipping-ready is reported.
- Missing verification, missing reviewer evidence, unresolved risks, policy blocks, and budget exhaustion keep the parent visibly blocked.
- Existing `odin` readback surfaces explain the orchestration state without a second console.
- No new runtime authority is introduced.

## Open Boundaries

- The first implementation may use deterministic fake executors before proving a live Codex headless lane.
- The first implementation does not merge, deploy, publish, or externally mutate anything as part of shipping-ready.
- Recursive delegation remains out of scope.
- Cross-repo orchestration remains out of scope unless a later design defines multi-project policy.
