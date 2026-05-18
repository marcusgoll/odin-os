# Work Execution State Contract

Odin work execution is proven through durable runtime objects, not agent
self-report. This contract defines which object owns each operator-visible state
claim and which command surface must prove it.

## Canonical Objects

- Canonical operator object: `Work Item`.
- Physical compatibility table: `tasks`.
- Canonical execution object: `Run Attempt`.
- Physical compatibility table: `runs`.
- Canonical execution entrypoint family: `odin work` and `odin task run`.
- Canonical Work Item readback: `odin jobs` until a future rename or alias is
  explicitly designed.
- Canonical Run Attempt readback: `odin runs`.

Registry workflows and agent definitions can describe how work should be
performed. They are authored assets, not runtime authority, until Odin invokes
them through a Work Item and Run Attempt.

`odin work orchestrate` is a thin work-execution surface over these existing
authorities. `odin work orchestrate plan` creates a reviewable parent Work Item
and plan artifact; later orchestration readback must still resolve through Work
Item, Run Attempt, delegation, approval, artifact, event, and projection state.
There is no parallel orchestration engine behind this command family.

## State Ownership Rules

- `drafted` is not a Work Item status.
  Drafts belong to intake, review, proposal, ticket-generation, or another
  source-specific pre-work surface.
- `approved` is not a Work Item status.
  Approval belongs to an Approval Request or a source-owned review decision.
- `done` is never persisted as a primary Work Item status.
  It is an operator bucket derived from terminal states.
- `blocked` must include a non-empty `blocked_reason` on the owning Work Item
  when the block is represented in work execution.
- `running` requires a linked active Run Attempt visible through `odin runs`.
- Failed retryability is derived from retry policy, counters, and failure
  analysis; it is not encoded by the `failed` status alone.

## Work Execution State Matrix

| Operator concept | Canonical owner | Stored state | Required proof |
| --- | --- | --- | --- |
| `drafted` | Intake / Review / proposal source | source-specific review or draft status | visible in `odin review` or the source command; no Work Item is required |
| `queued` | Work Execution | `tasks.status = queued` | visible in `odin jobs`; no active `runs` row is required |
| `preparing` | Work Execution | `tasks.status = preparing`, `runs.status = preparing` | visible during dispatch preparation when captured by tests or operator readback |
| `running` | Work Execution | `tasks.status = running`, `runs.status = running`, `tasks.current_run_id = runs.id` | visible in both `odin jobs` and `odin runs` |
| `blocked` | owning workflow or policy gate | `tasks.status = blocked`, non-empty `blocked_reason` | visible in `odin jobs`, `odin work status`, and the relevant queue such as approvals or review |
| `approved` | Approval or source workflow | `approvals.status = approved` or source-specific decision | visible in `odin approvals`, `odin review`, or workflow detail, not as Work Item status |
| `completed` | Work Execution | `tasks.status = completed`, terminal run evidence | visible in `odin jobs` and `odin runs` / `odin runs show` |
| `failed` | Work Execution / Recovery | `tasks.status = failed`, failed run evidence, optional failure analysis | visible in `odin jobs`, `odin runs`, and `odin review` failed-work when retry or follow-up applies |
| `canceled` | Work Execution | `tasks.status = canceled` or compatibility `cancelled` | visible in `odin jobs`; no active run remains |
| `done` | operator projection | derived from terminal statuses | never persisted as primary status |

## Command Proof Matrix

Each state claim must map to one of these existing operator surfaces:

| Command | Proof responsibility |
| --- | --- |
| `odin work status [--json]` | counts Work Items, open Work Items, active Run Attempts, pending approvals, delivery profiles, failed retryable Work Items, retry-blocked Work Items, explicit intent Work Items, fallback intent Work Items, and any intent backfilled during the readback |
| `odin work start --project <key> --title <text> [--intent ...]` | creates a queued Work Item and persists explicit operator intent when provided or derived delivery-profile intent when omitted |
| `odin work orchestrate plan --project <key> --objective <text> [--json]` | creates an orchestration-plan Work Item and immutable plan artifact without launching child work |
| `odin work orchestrate approve --task <id\|key> [--json]` | appends an approved immutable plan version so the operator can admit the plan without direct store edits |
| `odin work orchestrate status --task <id\|key> [--json]` | reads orchestration state from the existing Work Item, Run Attempt, delegation, approval, artifact, event, and projection substrate |
| `odin work orchestrate start --from-plan <id\|key> [--json]` | admits an approved plan into existing delegation and Work Item execution surfaces when policy, approval, and scope gates pass |
| `odin work orchestrate review --task <id\|key> [--json]` | reports or runs the review gate through existing review, artifact, and convergence evidence |
| `odin work dispatch --task <id\|key> --json` | admits dispatch, creates a Run Attempt, or blocks with a policy/approval reason |
| `odin work execute --task <id\|key> --json` | executes an already dispatched Run Attempt and reports terminal state |
| `odin task run --project <key> --title <text> --json` | proves the compatibility create-and-execute path |
| `odin jobs --json` | proves Work Item status, intent, blocked reason, and current run linkage |
| `odin runs --json` | proves Run Attempt status, executor, attempt number, and Work Item linkage |
| `odin approvals all --json` | proves approval requests created by high-risk or policy-gated work |
| `odin review list --json` | proves draft/review visibility and failed-work review visibility when applicable |

## Compatibility Boundaries

Storage-era names such as `tasks`, `jobs`, and `runs` remain valid compatibility
surfaces. They should not be renamed or replaced in this contract slice.

Active legacy Work Items without `execution_intent` are backfilled by
`odin work status` using the existing task execution-intent classifier and the
current delivery profiles. This backfill only updates intent metadata and emits
the normal `task.queue_state_changed` audit event; it must not dispatch,
execute, approve, or otherwise advance old work. Terminal legacy items and
unknown project records remain visibly counted as fallback intent.

Do not introduce parallel queues, workflow-run tables, executor frameworks, or
prompt-agent runtime authority to satisfy state readback. New workflow types
must compile down to the same Work Item, Run Attempt, approval, review, event,
and artifact surfaces unless a later ADR explicitly changes the authority
model.
