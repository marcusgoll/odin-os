# Sandboxed Execution Design

Date: 2026-05-18
Status: approved for implementation planning by active Codex Goal
Repo: odin-os

## Objective

Design Sandboxed Execution for Odin-OS so each mutating Worker runs in isolation with its own task-owned repo copy and no direct mutation risk to the canonical checkout or production systems.

This design is for managed-project software work. It does not grant autonomous production deployment, broaden external side effects, or create a new executor authority.

## Audit Summary

Inspected the current Odin-OS repo rules, domain language, managed-project policy, worktree contract, executor contract, Codex headless driver, delegation runtime, and adjacent Factory Lane and Multi-Agent Orchestration designs.

Relevant artifacts:

- `AGENTS.md`
- `CONTEXT.md`
- `docs/contracts/git-worktrees.md`
- `docs/contracts/workspace-context-map.md`
- `docs/superpowers/specs/2026-05-18-multi-agent-orchestration-design.md`
- `docs/superpowers/specs/2026-05-18-software-factory-lane-design.md`
- `internal/core/projects/manifest.go`
- `internal/vcs/worktrees/manager.go`
- `internal/executors/contract/types.go`
- `internal/executors/codex/adapter.go`
- `scripts/drivers/codex-headless.sh`
- `internal/runtime/delegations/service.go`

Observed current state:

- Odin already defines **Managed Project**, **Worker**, **Work Item**, **Run Attempt**, **Approval Request**, and **Operator Surface** language.
- Managed-project policy already includes branch rules such as `require_worktree`, task branches, protected branches, merge policy, and destructive-operation approval gates.
- `docs/contracts/git-worktrees.md` already defines task-owned branch naming, worktree roots, mutable worktree paths, and the rule that read-only tasks do not allocate mutable leases.
- `internal/vcs/worktrees.Manager` already owns lease cleanup and refuses unsafe paths and dirty cleanup without explicit force approval.
- `internal/executors/contract.TaskSpec` already carries metadata, tool policy, requirements, budget, task kind, and scope.
- The Codex headless executor already passes task metadata to `scripts/drivers/codex-headless.sh`, and the driver already chooses `metadata.worktree_path` before `metadata.repo_root` as its working directory.
- The Codex driver already rejects `ODIN_CODEX_SANDBOX_MODE=danger-full-access`; it supports `read-only` and `workspace-write`.
- `internal/runtime/delegations.Service` already creates parent work, child delegations, child work items, child run attempts, and child artifacts.
- Factory Lane and Multi-Agent Orchestration already require managed-project governance, child authority narrowing, review gates, and fail-closed behavior for missing worktree isolation.

## Existing Gaps

Sandboxing is partial rather than guaranteed:

- Worker admission does not yet make a leased isolated worktree a hard precondition for every mutating managed-project Worker.
- Executor metadata can include `worktree_path`, but the contract does not yet require it when project policy requires worktree isolation.
- The Codex driver uses a worktree path when provided, but Odin does not yet fail closed when a mutating task would fall back to `repo_root`.
- There is no explicit runtime evidence bundle that says which branch, worktree lease, sandbox mode, and production-mutation boundary applied to a Run Attempt.
- Delegated child Workers can run in waves, but child admission needs explicit write-scope and lease checks before execution.
- Operator readback does not yet make sandbox isolation status a first-class explanation on `work status`, `runs`, review, or Factory Lane closeout evidence.

## Noninteractive Design Checkpoints

Question considered: Should Sandboxed Execution be a new executor type or a project-governance admission invariant?

Recommended answer: Project-governance admission invariant plus thin executor metadata enforcement.

Assumed answer: Project-governance admission invariant plus thin executor metadata enforcement.

Rationale: Odin already has executor routing, worktree leases, managed-project policy, and Codex sandbox flags. A new executor type would duplicate authority instead of making the existing execution path safer.

Question considered: Should every task get a repo copy?

Recommended answer: Only mutating managed-project Workers require a mutable worktree lease; read-only tasks may run without one but must be marked read-only and prevented from writing.

Assumed answer: Mutating Workers require repo-copy isolation; read-only Workers stay lease-free.

Rationale: This matches `docs/contracts/git-worktrees.md` and avoids unnecessary lease churn for inspection-only tasks.

Question considered: Should sandboxing imply zero production access?

Recommended answer: Yes for v1 managed-project Workers. Production deployment, live service mutation, secrets changes, and destructive operations remain blocked behind existing approvals or separate handoffs.

Assumed answer: Sandboxed Execution protects the repo and production by default; it does not authorize production deployment.

Rationale: The user's stated requirement is zero production-system risk.

## Selected Approach

Make Sandboxed Execution a Work Execution admission invariant for managed-project Workers.

The invariant:

> A mutating managed-project Worker may execute only inside a task-owned leased worktree on a task-owned branch, with executor metadata that identifies the lease, branch, worktree path, sandbox mode, allowed write scope, production-mutation boundary, and required verification.

The executor adapter remains a thin runner. It receives the approved worktree path and sandbox mode from Work Execution and must fail closed if policy requires a worktree but no valid `worktree_path` is present.

## Architecture

Sandboxed Execution sits across existing contexts:

- **Project governance** owns project policy, branch/worktree rules, protected branches, and approval gates.
- **Work execution** owns admission, Run Attempts, Worker dispatch, delegation, retry, and evidence.
- **Integrations** own Git/worktree operations and executor adapters.
- **Observability** exposes read-only sandbox status and proof.

The canonical flow:

```text
Work Item admitted for managed-project mutation
  -> resolve project policy and execution intent
  -> allocate task branch and leased worktree
  -> write lease metadata onto Run Attempt / TaskSpec
  -> executor runs with workdir = lease.worktree_path
  -> executor sandbox mode = workspace-write unless task is read-only
  -> record sandbox evidence and verification output
  -> review/PR/merge gates consume the evidence
```

No Worker should mutate the canonical repo root. The canonical repo remains source/reference only.

## Components

### Sandboxed Admission Gate

Add or deepen a Work Execution admission check that runs before a Worker starts.

Inputs:

- Work Item
- Run Attempt intent
- Managed Project policy
- requested write scope
- executor route
- existing lease state

Rules:

- Read-only work may run without a mutable lease only when task kind, execution intent, and tool policy are read-only.
- Mutating managed-project work requires `require_worktree=true` or an equivalent policy-derived requirement.
- A task-owned branch and worktree lease must exist before executor dispatch.
- The lease path must be outside the canonical repo root and under an approved worktree root.
- Parallel Workers must have disjoint write scopes or an ordering barrier.
- Child Worker authority may only narrow parent authority.
- Missing lease, unsafe path, overlapping write scope, missing approval, or ambiguous project policy blocks execution.

### Worktree Lease Binding

Each mutating Worker should bind to one lease:

- project key
- task id
- run id
- attempt number
- branch name
- worktree path
- repo root
- base revision
- lease status
- cleanup eligibility
- dirty state when cleanup is requested

The existing worktree lease and cleanup system should remain the authority. Add fields only if current lease records cannot identify the run/attempt/branch evidence required for operator readback.

### Executor Metadata Contract

Extend the executor dispatch convention so managed-project Worker TaskSpecs include:

- `project_key`
- `repo_root`
- `worktree_path`
- `branch_name`
- `base_ref`
- `sandbox_mode`
- `allowed_write_scope`
- `production_access=none`
- `worktree_lease_id`
- `execution_intent`

Executors must fail closed when:

- `sandbox_mode=danger-full-access`
- policy requires a worktree but `worktree_path` is missing
- `worktree_path` is not an existing directory
- `worktree_path` is the canonical repo root
- requested production access is anything other than `none` for v1 Sandboxed Execution

For Codex headless, `ODIN_CODEX_SANDBOX_MODE=workspace-write` is the default for mutating Workers, and `read-only` is the default for read-only Workers. The driver must not fall back from missing `worktree_path` to `repo_root` when project policy requires isolation.

### Delegated Worker Isolation

For Multi-Agent Orchestration and Factory Lane, each child implementation Worker receives its own lease unless a plan explicitly declares a shared sequential worktree.

Default:

- one child Worker
- one branch
- one worktree
- one lease
- one bounded write scope

Parallel execution requires disjoint write scopes. If scopes overlap, Odin must either place those children in separate ordered waves or block admission.

Reviewer Workers are read-only by default. They inspect artifacts, diffs, and verification evidence without a mutable lease unless the review task explicitly needs to create files.

### Sandbox Evidence Bundle

Each Worker Run Attempt should record sandbox evidence:

- sandbox policy version
- project policy snapshot
- worktree lease id
- branch name
- worktree path
- canonical repo root
- base revision
- sandbox mode
- allowed write scope
- executor key
- production access boundary
- verification commands and result summaries

This evidence should be readable through existing operator surfaces:

- `odin runs`
- `odin work status`
- `odin review`
- Factory Lane closeout evidence
- overview projections when relevant

## Error Handling

Fail closed when:

- project policy cannot be resolved
- mutating work lacks a lease
- lease path is unsafe or inside the canonical repo root
- executor route cannot prove it will run in the lease path
- sandbox mode is unsupported or `danger-full-access`
- write scopes overlap across parallel Workers
- a child Worker asks for broader authority than the parent
- production access is requested
- cleanup would remove a dirty worktree without explicit approval
- verification evidence is missing

Blocked states should use existing Work Item, Run Attempt, review, approval, and projection surfaces. Do not hide sandbox failures in executor logs only.

## Security Review

This design touches runners, executors, shell wrappers, filesystem mutation, worktree cleanup, approval policy, and production safety.

Security constraints:

- No mutating managed-project Worker runs in the canonical repo root.
- No v1 Sandboxed Execution Worker has production system access.
- No executor may use `danger-full-access`.
- Worktree paths must be validated against approved roots.
- Dirty cleanup requires explicit force approval identity and reason.
- Child authority must narrow parent authority.
- Read-only tasks must use read-only sandbox mode and must not create mutable leases.
- PR creation and merge gates remain governed by Factory Lane or finishing policy; sandboxing does not imply shipping approval.
- Secrets, credential changes, deployment, destructive git operations, and production mutation remain separate approval paths.

## Testing And Proof

Implementation planning should include:

- Project policy tests proving `require_worktree` blocks mutating work without a lease.
- Worktree lease tests proving branch/path/lease metadata binds to task/run/attempt.
- Executor contract tests proving missing `worktree_path` fails closed when isolation is required.
- Codex driver tests proving `danger-full-access` is rejected and `workspace-write` uses the lease path.
- Delegation tests proving child Workers get isolated leases and overlapping write scopes block or serialize.
- Projection tests proving sandbox evidence appears in `runs`, `work status`, or review readback.
- Cleanup tests proving dirty worktrees are preserved unless force-approved.
- Security tests proving production access is `none` for v1 sandboxed Workers.

Repo-owned proof should use a temporary runtime root and real Odin commands after implementation:

```bash
cd /home/orchestrator/odin-os && go test ./internal/vcs/worktrees ./internal/executors/codex ./internal/executors/contract ./internal/runtime/delegations ./internal/runtime/jobs ./internal/runtime/projections ./internal/cli/commands
cd /home/orchestrator/odin-os && go test ./...
cd /home/orchestrator/odin-os && go build -o ./bin/odin ./cmd/odin-os
```

Implementation planning must add the exact real `./bin/odin` operator proof command for the chosen entrypoint, plus `runs` and `work status` readbacks against the same temporary `ODIN_ROOT`. The proof must show a mutating managed-project Worker blocked without a lease and succeeding inside a leased worktree with sandbox evidence.

## Success Criteria

- Mutating managed-project Workers cannot start without a task-owned branch and leased worktree.
- Executors receive and use the leased worktree path as the workdir.
- Codex headless cannot use `danger-full-access`.
- Read-only Workers can remain lease-free but are constrained to read-only sandbox mode and read-only tool policy.
- Parallel child Workers either have disjoint write scopes or are blocked/serialized.
- Production access remains `none` in v1 Sandboxed Execution.
- Operators can see sandbox evidence through existing Odin readback surfaces.
- Cleanup preserves dirty worktrees unless explicitly force-approved.
- No new runtime authority, queue, or executor framework is introduced.

## Non-Goals

- No production deployment autonomy.
- No direct live service mutation.
- No provider-native cloud sandbox product path.
- No new executor framework.
- No recursive delegation.
- No shared mutable worktree for parallel Workers by default.
- No cleanup of dirty worktrees without explicit force approval.

## Remaining Risks

- The exact operator command that starts sandboxed managed-project execution is still tied to the Factory Lane and Multi-Agent Orchestration implementation path.
- Existing dirty local checkout state can obscure proof if tests are not run from a clean or explicitly isolated harness.
- Some current executor paths may assume fallback to `repo_root`; implementation must find and close those fallbacks where policy requires isolation.
- Lease metadata may need small schema additions if current records cannot support run-attempt readback.
