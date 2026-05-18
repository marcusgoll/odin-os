# Curated Capabilities Design

Date: 2026-05-18
Status: approved design under active Codex Goal
Repo: odin-os

## Objective

Design Odin-OS Curated Capabilities so Odin exposes a small, high-quality set of operator-trustworthy tools for managed software work:

- edit code
- run repo-owned tests
- create pull requests
- call approved APIs

Tool quality matters more than quantity. A capability is useful only when Odin can validate its inputs, enforce policy, route it through the right runtime authority, persist evidence, and read it back through existing operator surfaces.

This design is a specification only. It does not implement new code paths.

## Audit Summary

Relevant existing artifacts:

- `AGENTS.md`
- `docs/contracts/capability-catalog.md`
- `docs/contracts/capability-gateway.md`
- `docs/contracts/executor-contract.md`
- `docs/contracts/github-tracker-mutations.md`
- `docs/contracts/live-driver-tools.md`
- `docs/contracts/work-execution-state.md`
- `docs/superpowers/specs/2026-05-18-software-factory-lane-design.md`
- `internal/core/capabilities`
- `internal/tools/catalog`
- `internal/tools/invocation`
- `internal/api/http/capabilities.go`
- `internal/cli/commands/work.go`
- `internal/cli/commands/intake.go`

Observed current state:

- Odin already has a capability catalog and gateway with list, show, invoke, and run lookup surfaces.
- Capability truth already separates authored inventory from runtime-proven capability.
- Builtin tools exist, but the current catalog is mostly domain/browser/status oriented and does not yet define the software-work capability set as a curated operator product.
- The invocation service has real adapter seams for live drivers, browser tools, calendar tools, and approval-gated external mutation.
- Work execution already uses Work Items, Run Attempts, approvals, review, jobs, runs, and managed-project policy as runtime authority.
- The Software Factory Lane design already defines the production path from intake through merged PR.
- The executor contract already requires structured `TaskSpec`, capability requirements, tool policy, route selection, worker environment allowlisting, and explicit failure when no configured route satisfies the task.
- GitHub issue mutation has an approval contract, but pull request creation, review, merge, and branch deletion are explicitly outside that contract and need their own bounded capability contract before live mutation wiring is considered complete.

Existing gaps:

- There is no named curated capability tier for software-work tools.
- Tool descriptors do not yet carry enough quality metadata to explain why one tool is preferred, deprecated, blocked, or runtime-proven.
- Software-work capabilities are not yet grouped around the four high-value actions: code edit, test run, PR creation, and approved API call.
- PR creation and approved API calls do not yet have a single capability contract that ties input validation, approval requirements, token boundaries, dry-run behavior, execution, and evidence together.
- Operator readback can show work and runs, but not yet a clear "this was the curated capability selected, with this quality/proof level" explanation.

## Noninteractive Design Checkpoints

Visual companion: skipped. This is a text/domain design, not a UI or visual-layout decision.

Question considered: Should Curated Capabilities be a new tool runtime or a curated layer over the existing capability gateway and Work Execution model?

Recommended answer: Curated layer over the existing capability gateway and Work Execution model.

Assumed answer: Curated layer over the existing gateway and Work Execution model.

Rationale: Odin already has capability descriptors, invocation, policy, work execution, run evidence, and operator readbacks. A new runtime would duplicate authority.

Question considered: Should v1 optimize for breadth of connectors or depth of software-delivery tools?

Recommended answer: Depth of software-delivery tools.

Assumed answer: Depth of software-delivery tools.

Rationale: The goal explicitly values tool quality over quantity. The first tranche should make the core software loop trustworthy before adding more domains.

Question considered: Should PR creation and API calls be available directly from raw capability invoke?

Recommended answer: Only through explicit scope, caller identity, validation, dry-run where applicable, and approval policy. Mutating project work should normally attach to a Work Item and Run Attempt.

Assumed answer: Governed invocation only.

Rationale: Odin's runtime authority is SQLite-backed work, approvals, review, and run evidence. Raw invocation should not bypass managed-project governance.

Approval source: Active Codex Goal `Brainstorm and produce an Odin-OS design/spec for Curated Capabilities: edit code, run tests, create PRs, and call APIs, with tool quality prioritized over tool quantity.`

## Approaches Considered

### Recommended: Curated Quality Tier Over Existing Capabilities

Add a curated software-work tier to the existing capability model. Each curated capability is a descriptor plus an implementation binding, policy classification, proof contract, and operator readback. Curated capabilities compile into existing Work Items, Run Attempts, approvals, review entries, PR handoffs, artifacts, and events.

Trade-off: This requires tightening descriptor metadata and gateway/readback behavior before adding many tools, but it keeps Odin's authority model coherent.

### Alternative: New `odin tools` Runtime

Create a separate runtime and command group for tool execution, independent of Work Execution.

Trade-off: This would make the product surface easy to name, but it creates a second execution authority, weakens policy consistency, and risks repeating the same work/run/review machinery.

### Alternative: Registry-Only Curation

Curate by writing registry entries and docs, without changing runtime metadata or proof behavior.

Trade-off: This is fast, but it repeats the known authored-inventory problem. A tool would look available before Odin can prove invocation, policy enforcement, durable state, and audit evidence.

## Selected Design

Curated Capabilities is a quality gate and product surface for a small set of high-value software-work capabilities. It does not replace the capability gateway, executor routing, Work Execution, review queue, approval system, or Factory Lane.

The v1 curated set is:

1. `code.edit`
2. `tests.run`
3. `pull_request.create`
4. `api.call`

Each curated capability must satisfy the same minimum bar:

- stable descriptor and version
- explicit scope model
- typed input and output schema
- policy classification
- approval requirements
- implementation binding
- dry-run support when the capability mutates external state
- persisted Run Attempt or run envelope
- artifact and evidence contract
- operator readback through existing Odin surfaces
- tests proving allowed, denied, invalid, unavailable, and evidence paths

Curated status is not permanent. A capability can be `curated`, `provisional`, `deprecated`, `blocked`, or `retired`. The status is operator-visible and must not hide runtime truth.

## Architecture

Curated Capabilities spans existing Odin contexts:

- **Capability gateway** owns discovery, descriptor expansion, schema validation, policy preflight, invoke routing, and run lookup.
- **Work Execution** owns managed-project mutation, Work Items, Run Attempts, blocked reasons, artifacts, review, approval linkage, and completion evidence.
- **Executor routing** owns provider selection for code editing and test execution when a Worker is required.
- **Tracker/VCS integration** owns GitHub and local git operations behind bounded interfaces.
- **Policy and approvals** own high-risk, destructive, external mutation, token, and production boundaries.
- **Observability and operator surfaces** expose what was selected, what ran, why it was allowed or blocked, and what evidence exists.

Canonical flow for managed-project mutation:

```text
operator request or reviewed intake
  -> Work Item
  -> curated capability selection
  -> policy and schema preflight
  -> Run Attempt
  -> executor or adapter invocation
  -> artifacts, events, and evidence
  -> review / PR handoff / approval gate when required
  -> operator readback
```

For read-only discovery, `odin capabilities list/show` and HTTP `GET /capabilities` remain valid without creating Work Items. For mutating software-work capabilities, the preferred path is a Work Item and Run Attempt so Odin can enforce project policy and preserve evidence.

## Capability Definitions

### `code.edit`

Purpose: perform bounded code changes in a managed project.

Authority:

- Requires a managed project.
- Requires a Work Item and Run Attempt for mutation.
- Requires sandbox/worktree isolation when project policy requires it.
- Uses executor routing rather than a direct file-edit tool when work is delegated to an agent or worker.

Inputs:

- project key
- objective
- allowed write scope
- branch/worktree requirement
- verification expectation
- optional base ref

Outputs:

- changed files
- branch and worktree evidence
- run status
- verification recommendations
- artifacts or links to patch/diff evidence

Blocked when:

- project policy is unknown
- write scope is missing or too broad
- worktree isolation is required but unavailable
- requested change touches protected paths without approval
- executor route cannot satisfy capability requirements

### `tests.run`

Purpose: run repo-owned verification commands and report structured results.

Authority:

- Prefers repo-owned commands from manifests, docs, Makefile targets, or established test scripts.
- May run outside a mutable worktree for read-only verification, but must record the working directory and command source.
- Must not invent ad hoc verification when a repo-owned proof path exists.

Inputs:

- project key or repo path
- command key or explicit repo-owned command
- scope such as focused, package, full CI, e2e
- timeout and resource budget

Outputs:

- command executed
- cwd
- exit status
- duration
- summarized stdout/stderr
- artifact refs for full logs

Blocked when:

- command is not repo-owned or allowlisted
- cwd is unsafe
- command requires missing dependencies and no setup path exists
- timeout/resource budget is exceeded

### `pull_request.create`

Purpose: create or hand off a pull request from an Odin-governed branch.

Authority:

- Requires a Work Item, Run Attempt evidence, branch evidence, and project policy.
- Requires dry-run preview before live GitHub mutation unless a project policy explicitly allows direct PR creation for the work class.
- Must not merge, delete branches, change repo settings, or edit unrelated PRs.
- Must keep GitHub tokens at the adapter boundary and never pass them to workers.

Inputs:

- project key
- branch
- base branch
- title
- body
- linked Work Item / Run Attempt
- verification evidence refs
- dry-run flag

Outputs:

- dry-run proposal or PR URL
- provider request summary
- linked Work Item / Run Attempt ids
- persisted event and artifact evidence

Blocked when:

- branch is not task-owned or policy-compliant
- required verification evidence is missing
- PR body template/check requirements are unmet
- token or repo target is ambiguous
- approval is required and not granted

### `api.call`

Purpose: call approved external or internal APIs through typed, policy-aware adapters.

Authority:

- Uses named adapters, not arbitrary HTTP.
- Read-only calls may run as capability invocations when descriptor permissions allow them.
- External mutations require approval, dry-run preview where possible, exact target matching, and persisted evidence.
- Secrets stay at adapter boundaries and are redacted from all outputs.

Inputs:

- adapter key
- operation key
- typed input payload
- scope and caller identity
- dry-run flag for mutating operations

Outputs:

- operation status
- redacted response summary
- durable artifact refs
- provider request id or idempotency key when available

Blocked when:

- adapter is not curated or enabled
- operation is not declared
- caller identity is missing
- token is missing or unsafe
- mutation lacks approval
- response is ambiguous or includes unredacted secret-like data

## Quality Model

Curated capabilities add fields or derived metadata to descriptors:

- `curation_status`: `curated`, `provisional`, `deprecated`, `blocked`, or `retired`
- `quality_level`: `runtime_proven`, `partial`, or `authored_only`
- `risk_class`: `read_only`, `workspace_mutation`, `external_mutation`, `destructive`, or `production`
- `proof_requirements`: invocation, policy, durable state, artifact, operator readback
- `preferred_for`: the operator task types this capability should handle
- `blocked_reason`: required when status is blocked
- `replacement`: optional successor capability for deprecated tools

The catalog may contain many authored capabilities, but curated views should show only tools that meet the quality bar or have an explicit provisional reason. Provisional tools must be visibly marked and should not be selected automatically for Factory Lane work unless a project policy allows them.

## Operator Surfaces

Use existing surfaces first:

- `odin capabilities list --curated`
- `odin capabilities show <id>`
- `odin work status`
- `odin jobs`
- `odin runs`
- `odin review`
- `odin approvals`

Future thin adapters may add:

- `odin capabilities doctor`
- `odin capabilities invoke <id> --work-item <id> --json`
- `odin tools curated`

Those commands must stay adapters over capability gateway, Work Execution, approvals, and run evidence. They must not create a second tool runtime.

## Data And Evidence

Every curated invocation must preserve:

- capability id and version
- curation status at invocation time
- selected implementation binding
- project/scope/caller identity
- policy decision
- approval id when applicable
- input validation result
- execution route
- command or API operation summary
- output summary
- artifact refs
- error code and blocked reason when failed

For Work Item-backed capabilities, this evidence belongs on the Run Attempt and related artifacts/events. For direct read-only gateway invocation, the run envelope must preserve the same fields that apply.

## Error Handling

Fail closed when:

- descriptor version is missing or ambiguous
- input schema validation fails
- caller identity is empty for invocation
- policy cannot classify risk
- project policy cannot be resolved
- required approval is missing, stale, denied, expired, or target-mismatched
- implementation binding is unavailable
- token or credential handling cannot be proven safe
- command or API response cannot be redacted safely
- output evidence is missing

Errors should be structured and operator-readable. Blocked managed-project work should set a non-empty blocked reason and appear in existing work, approval, review, jobs, and runs readbacks.

## Security Review

This design touches tool invocation, code mutation, test execution, PR creation, API calls, tokens, worker routing, filesystem mutation, and external side effects.

Security constraints:

- No arbitrary shell or arbitrary HTTP capability in v1.
- No raw GitHub token, API token, secret, password, cookie, or credential may enter prompts, worker context, logs, artifacts, PR bodies, comments, screenshots, or run outputs.
- Mutating code work must respect project policy, worktree isolation, protected branches, and approval gates.
- PR creation must be a bounded provider operation with dry-run support and exact target validation.
- API calls must be named operations on named adapters.
- External mutations require approval unless a future ADR grants a narrower exception.
- Curated status does not bypass policy; it only indicates the capability has met Odin's quality bar.

## Testing And Proof

Implementation planning should include:

- Descriptor validation tests for curated metadata and status transitions.
- Gateway tests for curated filtering, version resolution, caller identity, policy denial, and run envelope evidence.
- `code.edit` admission tests for managed-project scope, write scope, worktree policy, protected path block, and executor route failure.
- `tests.run` tests for repo-owned command selection, unsafe cwd block, unavailable command block, timeout handling, and artifact persistence.
- `pull_request.create` tests for dry-run, missing evidence, bad branch, template failure, missing token, approval-required block, and successful fake provider creation.
- `api.call` tests for adapter allowlist, read-only success, external mutation approval, token redaction, invalid response block, and dry-run behavior.
- Operator readback tests through `odin capabilities`, `odin work status`, `odin jobs`, `odin runs`, `odin review`, and `odin approvals`.
- Real Odin proof against a temporary `ODIN_ROOT`.

Proof path for v1 should demonstrate:

1. List curated capabilities.
2. Start a fixture managed-project Work Item.
3. Select `code.edit` and record a blocked or dry-run-safe edit route in an isolated worktree.
4. Run a repo-owned test command through `tests.run`.
5. Produce a dry-run PR proposal through `pull_request.create`.
6. Call a fixture read-only API through `api.call`.
7. Read back all evidence through existing Odin operator surfaces.

## Success Criteria

- Operators can see a small curated set of software-work capabilities without confusing authored inventory for proven tooling.
- Factory Lane and managed-project work can select code edit, test run, PR creation, and API call capabilities through existing governance.
- Every curated invocation has schema validation, policy decision, evidence, and operator readback.
- Mutating capabilities fail closed when approval, project policy, token boundary, worktree isolation, or evidence is incomplete.
- Adding future tools is slower but safer: a new tool must satisfy the curated quality bar before it appears as preferred automation.

## Out Of Scope

- Production deployment automation.
- Arbitrary shell command execution.
- Arbitrary HTTP request execution.
- Autonomous PR merge beyond existing Factory Lane merge-when-green policy.
- GitHub issue mutation changes beyond the existing tracker mutation contract.
- Provider-specific marketplace/plugin installation flows.
- Replacing `odin work`, `odin jobs`, `odin runs`, approvals, review, or the capability gateway.
