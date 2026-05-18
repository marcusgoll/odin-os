# Multi-Agent Orchestration Operations

Use `odin work orchestrate` when an operator wants one objective planned,
split into bounded implementation slices, reviewed, and reported through the
normal Odin work-execution surfaces.

## Operator Contract

`odin work orchestrate` is a thin work-execution surface over existing Work
Item, Run Attempt, delegation, approval, review, artifact, event, and projection
authority. It is not a second queue, workflow-run table, executor framework, or
provider-native swarm runtime. There is no parallel orchestration engine.

The first proven slice is deterministic and local:

- `odin work orchestrate plan` creates a parent orchestration-plan Work Item and
  immutable plan artifact.
- `odin work orchestrate approve` appends an approved immutable plan version
  through the same Work Item artifact authority.
- `odin work orchestrate status` reads that Work Item and artifact back through
  the repo-local binary.
- `shipping-ready is a projection over evidence`, not a primary persisted Work
  Item status.

Live `codex_headless` parallel executor readiness is not proven by this runbook
unless a later proof explicitly runs executor children, reviewer convergence,
and the repo-owned verification path through the live executor lane.

## Plan

Create a reviewable plan without launching child executor work:

```bash
odin work orchestrate plan \
  --project odin-core \
  --objective "Prove multi-agent orchestration smoke path" \
  --json
```

Expected proof:

- a JSON response with an orchestration parent task key
- `work_kind` or equivalent readback identifying the parent as an
  orchestration plan
- a plan version and reviewable plan artifact
- no child delegations or executor runs started by planning alone

## Start

Approve a reviewed plan before start:

```bash
odin work orchestrate approve --task <plan-task-key> --json
```

Expected proof:

- a new plan version is appended rather than overwriting the draft
- `approval_state` reads back as `approved`
- `admission_reason` is empty

Start is the admission point for an approved plan:

```bash
odin work orchestrate start --from-plan <plan-task-key> --json
```

Expected proof before treating start as successful:

- required approvals are resolved
- child slices have bounded roles, write scopes, budgets, and stop conditions
- same-wave write scopes are disjoint or ordered by an explicit barrier
- required verification commands and reviewer criteria are present
- materialized children appear through existing delegation, Work Item, Run
  Attempt, approval, artifact, and projection surfaces

Start must fail closed instead of launching partial hidden work when policy,
approval, scope, executor-route, verifier, or reviewer evidence is missing.

## Status

Read orchestration state through the existing work substrate:

```bash
odin work orchestrate status --task <plan-task-key> --json
```

Expected proof:

- parent Work Item identity and plan version
- plan approval or blocked/admission state
- child delegation and Run Attempt state when start has been proven
- pending approval, review, verification, and unresolved-risk state when present
- no second status model separate from Work Execution

For the deterministic local smoke path, status immediately after plan creation
proves readback of the parent plan only. It does not prove live child execution.

## Review

Run or read the review gate after executor children have produced required
result artifacts:

```bash
odin work orchestrate review --task <plan-task-key> --json
```

Expected proof before shipping is reported:

- all required child result artifacts exist
- reviewer output exists
- repo-owned verification evidence is present
- unresolved risks are empty or accepted through an approval path
- required approvals are resolved
- the aggregation gate is not blocked by missing verifier output, missing child
  artifacts, unresolved risks, or budget exhaustion

Review cannot bypass human approval where policy requires human approval, and
shipping-ready cannot imply merge, publish, deploy, send, spend, or other
external mutation.

## Fresh Local Smoke

Use a fresh temporary Odin root and the repo-local binary:

```bash
make build
tmp_root="$(mktemp -d)" && \
  ODIN_ROOT="$tmp_root" ./bin/odin work orchestrate plan \
    --project odin-core \
    --objective "Prove multi-agent orchestration smoke path" \
    --json && \
  ODIN_ROOT="$tmp_root" ./bin/odin work orchestrate approve \
    --task orchestration-plan-prove-multi-agent-orchestration-smoke-path \
    --json && \
  ODIN_ROOT="$tmp_root" ./bin/odin work orchestrate start \
    --from-plan orchestration-plan-prove-multi-agent-orchestration-smoke-path \
    --json && \
  ODIN_ROOT="$tmp_root" ./bin/odin work orchestrate status \
    --task orchestration-plan-prove-multi-agent-orchestration-smoke-path \
    --json
```

This smoke proves deterministic local operator flow for plan creation, approval,
delegation materialization, and status readback. It does not prove live
`codex_headless` parallel executor readiness, child mutation, reviewer
convergence, merge, deploy, publish, or external side effects.

## Non-Goals

- no parallel orchestration engine
- no new durable queue, workflow-run table, executor framework, or shipping
  status table
- no hidden background child work
- no recursive delegation in v1
- no cross-repo orchestration without a later policy design
- no claim that deterministic local plan/status proof is live headless executor
  readiness
