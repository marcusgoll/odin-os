# Sandboxed Execution Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use `superpowers:subagent-driven-development` for task-by-task execution or `superpowers:executing-plans` for inline execution. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Harden Odin-OS managed-project execution so every mutating Worker runs from a task-owned leased worktree with fail-closed executor admission and operator-visible sandbox evidence.

**Source of Truth:** `docs/superpowers/specs/2026-05-18-sandboxed-execution-design.md`

**Architecture:** Reuse Work Execution as the authority. `internal/vcs/leases` already allocates task-owned branch/worktree leases for mutating work, so this plan tightens the handoff from job admission to executor metadata, makes Codex and Sandcastle fail closed when isolation is required, binds delegated child Workers back to their lease, and exposes the result through existing run artifacts and `/runs show`.

**Tech Stack:** Go 1.25, SQLite store, existing Odin project manifests, `internal/runtime/jobs`, `internal/runtime/delegations`, `internal/executors/codex`, `internal/executors/sandcastle`, `internal/runtime/projections`, `internal/cli/repl`.

**Verification Strategy:** TDD through focused jobs, executor, delegation, projection, and REPL tests, then package group tests, full Go tests, build, and a fresh `ODIN_ROOT` real `./bin/odin` smoke path that proves sandbox evidence is readable without mutating the canonical repo.

**Approval Source:** Active Codex Goal `019e3894-e1f6-7992-acc6-9d2d4a343a65`; design and planning approved in noninteractive goal mode. Implementation is an execution handoff, not started by this plan.

---

## Scope Check

Proceeding with one plan: sandboxed execution hardening for managed-project Workers.

This is one coherent slice because the existing lease, executor, delegation, artifact, and readback seams already exist. The work closes enforcement and evidence gaps without adding a new executor, deployment pathway, container runtime, external service, or production mutation authority.

## File Map

- Modify: `internal/runtime/jobs/service.go`
  - Current responsibility: Creates and dispatches Work Item Run Attempts, prepares worktree leases, builds executor `TaskSpec` metadata, records execution evidence artifacts, and finalizes leases.
  - Planned change: Add a sandbox metadata helper that marks isolation requirements, lease identity, sandbox mode, production boundary, and allowed repo/worktree paths as Odin-authored metadata for mutating managed-project runs.

- Test: `internal/runtime/jobs/service_test.go`
  - Covers: Mutating task dispatch/execution carries authoritative sandbox metadata into executor specs, execution evidence artifacts, and reserved metadata merge behavior.

- Modify: `internal/executors/codex/adapter.go`
  - Current responsibility: Builds the headless Codex driver request from `TaskSpec` metadata and invokes the configured driver.
  - Planned change: Reject isolated mutating work when `worktree_path` is missing, equals `repo_root`, requests `danger-full-access`, or declares production access other than `none`.

- Test: `internal/executors/codex/adapter_test.go`
  - Covers: Codex fail-closed admission for missing or unsafe sandbox metadata and preserved happy path for isolated workspace-write execution.

- Modify: `internal/executors/sandcastle/adapter.go`
  - Current responsibility: Invokes the Sandcastle driver with `worktree_path` as the work directory.
  - Planned change: Apply the same fail-closed sandbox guard as Codex for isolated mutating work.

- Test: `internal/executors/sandcastle/adapter_test.go`
  - Covers: Sandcastle rejects missing or unsafe isolation metadata and still runs with a valid leased worktree.

- Modify: `internal/runtime/delegations/service.go`
  - Current responsibility: Creates child delegation tasks, executes them through Jobs, and records child task/run outcomes.
  - Planned change: After child execution, attach the active child worktree lease to the delegation using the existing store support.

- Test: `internal/runtime/delegations/service_test.go`
  - Covers: Mutating child delegations in managed projects record `worktree_lease_id` and branch evidence.

- Modify: `internal/runtime/projections/projections.go`
  - Current responsibility: Builds Work Item, Run Attempt, agenda, overview, and companion swarm projections from SQLite state.
  - Planned change: Include delegation lease fields in companion swarm readback when available so parent Worker status can prove child isolation without direct DB inspection.

- Test: `internal/runtime/projections/*_test.go`
  - Covers: Companion swarm projection includes sandbox lease identity and branch evidence for delegated Workers.

- Modify: `internal/cli/repl/shell_test.go`
  - Current responsibility: Tests operator REPL commands such as `/runs` and `/runs show`.
  - Planned change: Extend the run artifact readback test to prove `/runs show` displays `executor_evidence` details containing sandbox metadata.

- Modify: `docs/contracts/git-worktrees.md`
  - Current responsibility: Documents project-owned worktree and branch policy.
  - Planned change: Add the sandboxed-execution invariant that mutating managed-project Workers must use task-owned leased worktrees and may not fall back to the canonical repo.

- Modify: `docs/contracts/executor-contract.md`
  - Current responsibility: Documents executor metadata and behavior expectations.
  - Planned change: Document required sandbox metadata keys and fail-closed behavior for isolated mutating work.

## Task 1: Add Authoritative Sandbox Metadata To Job Execution

**Purpose:** Make job admission produce a durable sandbox evidence contract before executor adapters run.

**Files:**
- Modify: `internal/runtime/jobs/service.go`
- Test: `internal/runtime/jobs/service_test.go`

**Acceptance Criteria:**
- [ ] Mutating managed-project runs that require worktrees pass `requires_isolated_worktree=true`, `sandbox_mode=workspace-write`, `production_access=none`, `worktree_lease_id`, `worktree_lease_mode`, `repo_root`, `worktree_path`, and `branch_name` into `TaskSpec.Metadata`.
- [ ] Read-only or non-mutating runs do not claim mutating isolation requirements.
- [ ] Executor result metadata cannot overwrite Odin-authored sandbox fields.
- [ ] `executor_evidence` run artifacts include the same authoritative sandbox fields.

- [ ] **Step 1: Write the failing tests**

Update `internal/runtime/jobs/service_test.go` with these test names:

```go
func TestExecuteDispatchedRunAddsSandboxEvidenceMetadata(t *testing.T)
func TestExecutionMetadataForResultPreservesSandboxMetadataAuthority(t *testing.T)
```

Key assertions:

```go
metadata := capturedSpec.Metadata
if metadata["requires_isolated_worktree"] != "true" {
	t.Fatalf("requires_isolated_worktree = %q, want true", metadata["requires_isolated_worktree"])
}
if metadata["sandbox_mode"] != "workspace-write" || metadata["production_access"] != "none" {
	t.Fatalf("sandbox metadata = %+v, want workspace-write and production_access none", metadata)
}
if metadata["worktree_lease_id"] == "" || metadata["worktree_path"] == "" || metadata["branch_name"] == "" {
	t.Fatalf("missing lease evidence metadata: %+v", metadata)
}
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/jobs -run 'TestExecuteDispatchedRunAddsSandboxEvidenceMetadata|TestExecutionMetadataForResultPreservesSandboxMetadataAuthority' -count=1
```

Expected:

```text
FAIL because sandbox metadata keys are not yet populated or protected.
```

- [ ] **Step 3: Implement the minimal change**

Modify `internal/runtime/jobs/service.go` by adding one helper near existing worktree metadata helpers:

```go
func sandboxMetadataForAssignment(manifest projects.Manifest, task sqlite.Task, assignment leases.Assignment) map[string]string {
	metadata := map[string]string{
		"production_access": "none",
	}
	if mutationRequiresIsolatedWorktree(manifest, task) {
		metadata["requires_isolated_worktree"] = "true"
		metadata["sandbox_mode"] = "workspace-write"
		if assignment.LeaseID != 0 {
			metadata["worktree_lease_id"] = strconv.FormatInt(assignment.LeaseID, 10)
		}
		metadata["worktree_lease_mode"] = "mutable"
	}
	if strings.TrimSpace(assignment.RepoRoot) != "" {
		metadata["repo_root"] = strings.TrimSpace(assignment.RepoRoot)
	}
	if strings.TrimSpace(assignment.WorktreePath) != "" {
		metadata["worktree_path"] = strings.TrimSpace(assignment.WorktreePath)
	}
	if strings.TrimSpace(assignment.BranchName) != "" {
		metadata["branch_name"] = strings.TrimSpace(assignment.BranchName)
	}
	return metadata
}
```

Merge the helper output into `spec.Metadata` immediately after lease assignment in dispatch and execute paths. Extend `executorResultMetadataAllowed` so driver metadata still cannot override `requires_isolated_worktree`, `sandbox_mode`, `production_access`, `worktree_lease_id`, `worktree_lease_mode`, `repo_root`, `worktree_path`, or `branch_name`.

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/jobs -run 'TestExecuteDispatchedRunAddsSandboxEvidenceMetadata|TestExecutionMetadataForResultPreservesSandboxMetadataAuthority|TestExecuteDispatchedRunUsesActiveWorktreeLeaseMetadata' -count=1
```

Expected:

```text
ok  	odin-os/internal/runtime/jobs
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/jobs ./internal/vcs/leases ./internal/vcs/worktrees -count=1
```

Expected:

```text
ok results for all listed packages.
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/odin-os && git status --short
cd /home/orchestrator/odin-os && git add internal/runtime/jobs/service.go internal/runtime/jobs/service_test.go
cd /home/orchestrator/odin-os && git commit -m "feat: record sandbox execution metadata"
```

## Task 2: Make Executor Adapters Fail Closed Without Safe Isolation

**Purpose:** Prevent executor fallback to the canonical repo or unsafe sandbox settings when job admission says isolation is required.

**Files:**
- Modify: `internal/executors/codex/adapter.go`
- Test: `internal/executors/codex/adapter_test.go`
- Modify: `internal/executors/sandcastle/adapter.go`
- Test: `internal/executors/sandcastle/adapter_test.go`

**Acceptance Criteria:**
- [ ] Codex rejects `requires_isolated_worktree=true` when `worktree_path` is missing.
- [ ] Codex rejects `requires_isolated_worktree=true` when `worktree_path` equals `repo_root`.
- [ ] Codex rejects `sandbox_mode=danger-full-access`.
- [ ] Codex rejects `production_access` values other than `none`.
- [ ] Sandcastle enforces the same checks before invoking its driver.
- [ ] Valid leased worktree metadata still reaches the driver as the working directory.

- [ ] **Step 1: Write the failing tests**

Add or update tests with these names:

```go
func TestHeadlessRunTaskFailsWhenIsolationRequiredWithoutWorktreePath(t *testing.T)
func TestHeadlessRunTaskFailsWhenIsolationRequiredUsesRepoRootAsWorktree(t *testing.T)
func TestHeadlessRunTaskFailsOnDangerFullAccessSandboxMode(t *testing.T)
func TestHeadlessRunTaskFailsOnProductionAccess(t *testing.T)
func TestSandcastleRunTaskFailsWhenIsolationRequiredWithoutWorktreePath(t *testing.T)
func TestSandcastleRunTaskUsesLeasedWorktree(t *testing.T)
```

Key assertion:

```go
_, err := executor.RunTask(ctx, spec)
if err == nil || !strings.Contains(err.Error(), "isolated worktree required") {
	t.Fatalf("RunTask error = %v, want isolated worktree required", err)
}
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/executors/codex ./internal/executors/sandcastle -run 'Test(Headless|Sandcastle).*Isolation|TestHeadlessRunTaskFailsOn(DangerFullAccessSandboxMode|ProductionAccess)|TestSandcastleRunTaskUsesLeasedWorktree' -count=1
```

Expected:

```text
FAIL because executor adapters do not yet enforce the new sandbox metadata contract.
```

- [ ] **Step 3: Implement the minimal change**

Add an adapter-local guard, or a tiny shared helper only if both adapters can use it without import cycles:

```go
func validateSandboxMetadata(metadata map[string]string) error {
	if strings.EqualFold(strings.TrimSpace(metadata["sandbox_mode"]), "danger-full-access") {
		return fmt.Errorf("sandbox_mode danger-full-access is not allowed")
	}
	if production := strings.TrimSpace(metadata["production_access"]); production != "" && production != "none" {
		return fmt.Errorf("production access %q is not allowed", production)
	}
	if metadata["requires_isolated_worktree"] != "true" {
		return nil
	}
	repoRoot := filepath.Clean(strings.TrimSpace(metadata["repo_root"]))
	worktreePath := filepath.Clean(strings.TrimSpace(metadata["worktree_path"]))
	if worktreePath == "." || worktreePath == "" {
		return fmt.Errorf("isolated worktree required: worktree_path is empty")
	}
	if repoRoot != "." && repoRoot != "" && worktreePath == repoRoot {
		return fmt.Errorf("isolated worktree required: worktree_path must differ from repo_root")
	}
	return nil
}
```

Call the guard before constructing each driver request.

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/executors/codex ./internal/executors/sandcastle -run 'Test(Headless|Sandcastle).*Isolation|TestHeadlessRunTaskFailsOn(DangerFullAccessSandboxMode|ProductionAccess)|TestSandcastleRunTaskUsesLeasedWorktree' -count=1
```

Expected:

```text
ok results for both executor packages.
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/executors/codex ./internal/executors/sandcastle ./internal/executors/drivers ./internal/executors/contract -count=1
```

Expected:

```text
ok results for all listed packages.
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/odin-os && git status --short
cd /home/orchestrator/odin-os && git add internal/executors/codex/adapter.go internal/executors/codex/adapter_test.go internal/executors/sandcastle/adapter.go internal/executors/sandcastle/adapter_test.go
cd /home/orchestrator/odin-os && git commit -m "fix: fail closed without isolated executor worktrees"
```

## Task 3: Bind Delegated Workers To Their Worktree Leases

**Purpose:** Make child Worker isolation visible from the parent delegation record instead of requiring manual lease-table inspection.

**Files:**
- Modify: `internal/runtime/delegations/service.go`
- Test: `internal/runtime/delegations/service_test.go`

**Acceptance Criteria:**
- [ ] Mutating child delegations attach `worktree_lease_id` and `branch_name` after child execution creates a lease.
- [ ] Read-only child delegations do not require mutable lease evidence.
- [ ] Failed child execution still preserves any lease evidence created before failure.
- [ ] Existing delegation result artifact behavior is unchanged.

- [ ] **Step 1: Write the failing test**

Update `internal/runtime/delegations/service_test.go`:

```go
func TestPortalDeliveryAgentAttachesChildWorktreeLease(t *testing.T)
func TestPortalDeliveryAgentLeavesReadOnlyDelegationWithoutMutableLease(t *testing.T)
```

Key assertion:

```go
delegation, err := store.GetDelegation(ctx, delegationID)
if err != nil {
	t.Fatalf("GetDelegation() error = %v", err)
}
if delegation.WorktreeLeaseID == nil || strings.TrimSpace(delegation.BranchName) == "" {
	t.Fatalf("delegation lease evidence = %+v, want lease id and branch", delegation)
}
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/delegations -run 'TestPortalDeliveryAgent(AttachesChildWorktreeLease|LeavesReadOnlyDelegationWithoutMutableLease)' -count=1
```

Expected:

```text
FAIL because executed child delegations do not attach worktree lease evidence.
```

- [ ] **Step 3: Implement the minimal change**

In `internal/runtime/delegations/service.go`, after `Jobs.ExecuteTaskWithRequest` returns and before final delegation outcome persistence completes, load the active lease for the child task/run and attach it:

```go
if outcome.Run != nil {
	lease, err := service.Store.GetActiveWorktreeLeaseByTaskRun(ctx, childTask.ID, outcome.Run.ID)
	if err == nil && lease.ID != 0 {
		if err := service.Store.AttachDelegationWorktree(ctx, sqlite.AttachDelegationWorktreeParams{
			DelegationID:    delegation.ID,
			WorktreeLeaseID: lease.ID,
			BranchName:      lease.BranchName,
		}); err != nil {
			return err
		}
	}
}
```

If the store reports no active lease for a read-only child, continue. If the child is mutating and the project policy requires a worktree, return the existing child execution failure rather than masking it with delegation metadata handling.

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/delegations -run 'TestPortalDeliveryAgent(AttachesChildWorktreeLease|LeavesReadOnlyDelegationWithoutMutableLease)' -count=1
```

Expected:

```text
ok  	odin-os/internal/runtime/delegations
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/delegations ./internal/runtime/jobs ./internal/store/sqlite -count=1
```

Expected:

```text
ok results for all listed packages.
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/odin-os && git status --short
cd /home/orchestrator/odin-os && git add internal/runtime/delegations/service.go internal/runtime/delegations/service_test.go
cd /home/orchestrator/odin-os && git commit -m "feat: attach sandbox leases to delegations"
```

## Task 4: Surface Sandbox Evidence In Operator Readback

**Purpose:** Prove isolation through Odin's existing operator surfaces: run artifacts for individual Workers and companion swarm projection for delegated Workers.

**Files:**
- Modify: `internal/runtime/projections/projections.go`
- Test: `internal/runtime/projections/*_test.go`
- Modify: `internal/cli/repl/shell_test.go`

**Acceptance Criteria:**
- [ ] Companion swarm readback includes delegation lease id and branch evidence when the delegation has them.
- [ ] `/runs show` for a concrete run id displays `executor_evidence` artifact details containing `requires_isolated_worktree`, `worktree_lease_id`, `worktree_path`, `branch_name`, `sandbox_mode`, and `production_access`.
- [ ] Existing `/runs show` artifact output remains backward compatible.
- [ ] No new operator command is required for sandbox readback.

- [ ] **Step 1: Write the failing tests**

Add or update projection and REPL tests:

```go
func TestListCompanionSwarmViewsIncludesDelegationWorktreeEvidence(t *testing.T)
func TestShellRunsShowIncludesSandboxExecutorEvidence(t *testing.T)
```

Key REPL artifact assertion:

```go
for _, want := range []string{
	"artifact=executor_evidence",
	`"requires_isolated_worktree":"true"`,
	`"sandbox_mode":"workspace-write"`,
	`"production_access":"none"`,
	`"worktree_lease_id":"`,
} {
	if !strings.Contains(details, want) {
		t.Fatalf("details = %q, want %q", details, want)
	}
}
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/projections ./internal/cli/repl -run 'TestListCompanionSwarmViewsIncludesDelegationWorktreeEvidence|TestShellRunsShowIncludesSandboxExecutorEvidence' -count=1
```

Expected:

```text
FAIL because delegation projections do not expose worktree lease evidence yet.
```

- [ ] **Step 3: Implement the minimal change**

Extend the companion swarm query to select `d.worktree_lease_id` and `d.branch_name`, then add fields to the existing companion swarm child/delegation view struct rather than adding a new projection type. The REPL artifact path should need only a test update if `/runs show` already prints artifact details from `run_artifacts`.

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/projections ./internal/cli/repl -run 'TestListCompanionSwarmViewsIncludesDelegationWorktreeEvidence|TestShellRunsShowIncludesSandboxExecutorEvidence' -count=1
```

Expected:

```text
ok results for both packages.
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/projections ./internal/runtime/delegations ./internal/cli/repl -count=1
```

Expected:

```text
ok results for all listed packages.
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/odin-os && git status --short
cd /home/orchestrator/odin-os && git add internal/runtime/projections/projections.go internal/runtime/projections/*_test.go internal/cli/repl/shell_test.go
cd /home/orchestrator/odin-os && git commit -m "feat: show sandbox evidence in operator readback"
```

## Task 5: Document The Sandbox Contract And Prove The Full Slice

**Purpose:** Lock the invariant into repo-owned contracts and verify it through tests, build, and a real Odin command path.

**Files:**
- Modify: `docs/contracts/git-worktrees.md`
- Modify: `docs/contracts/executor-contract.md`

**Acceptance Criteria:**
- [ ] Git worktree docs state that mutating managed-project Workers must use task-owned leased worktrees.
- [ ] Executor docs state the required sandbox metadata keys and fail-closed behavior.
- [ ] Full relevant package tests pass.
- [ ] `go test ./...` passes.
- [ ] `go build -o ./bin/odin ./cmd/odin-os` passes.
- [ ] A fresh `ODIN_ROOT` real `./bin/odin` proof demonstrates the operator can read sandbox evidence through `/runs show` or the corresponding non-interactive run readback command chosen during implementation.

- [ ] **Step 1: Update contract docs**

Modify `docs/contracts/git-worktrees.md` and `docs/contracts/executor-contract.md` with these contract points:

```md
Mutating managed-project Workers execute only from a task-owned worktree lease on a task-owned branch. When project policy requires worktrees, executor adapters must fail closed if `requires_isolated_worktree=true` is present without a non-empty `worktree_path` distinct from `repo_root`.
```

- [ ] **Step 2: Run contract text checks**

Run:

```bash
cd /home/orchestrator/odin-os && rg -n "requires_isolated_worktree|sandbox_mode|production_access|task-owned worktree lease" docs/contracts/git-worktrees.md docs/contracts/executor-contract.md
```

Expected:

```text
The contract docs contain the sandbox metadata keys and task-owned worktree invariant.
```

- [ ] **Step 3: Run focused package tests**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/vcs/worktrees ./internal/vcs/leases ./internal/runtime/jobs ./internal/runtime/delegations ./internal/runtime/projections ./internal/executors/codex ./internal/executors/sandcastle ./internal/executors/contract ./internal/cli/repl -count=1
```

Expected:

```text
ok results for all listed packages.
```

- [ ] **Step 4: Run full tests**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./... -count=1
```

Expected:

```text
All packages pass.
```

- [ ] **Step 5: Build Odin**

Run:

```bash
cd /home/orchestrator/odin-os && go build -o ./bin/odin ./cmd/odin-os
```

Expected:

```text
Build succeeds and writes ./bin/odin.
```

- [ ] **Step 6: Prove the real operator path**

Run the repo-owned command path selected by the implemented entrypoint. Use a fresh runtime root to avoid the shared live database:

```bash
cd /home/orchestrator/odin-os && ODIN_ROOT="$(mktemp -d)" ./bin/odin work --help
cd /home/orchestrator/odin-os && ODIN_ROOT="$(mktemp -d)" ./bin/odin shell --help
```

Expected:

```text
The implemented proof command is reachable from ./bin/odin. The final implementation closeout includes the exact command that creates or loads a sandboxed run and the exact ./bin/odin readback that shows executor_evidence with sandbox fields.
```

- [ ] **Step 7: Commit**

```bash
cd /home/orchestrator/odin-os && git status --short
cd /home/orchestrator/odin-os && git add docs/contracts/git-worktrees.md docs/contracts/executor-contract.md
cd /home/orchestrator/odin-os && git commit -m "docs: document sandbox execution contract"
```

## Final Verification

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/vcs/worktrees ./internal/vcs/leases ./internal/runtime/jobs ./internal/runtime/delegations ./internal/runtime/projections ./internal/executors/codex ./internal/executors/sandcastle ./internal/executors/contract ./internal/cli/repl -count=1
cd /home/orchestrator/odin-os && go test ./... -count=1
cd /home/orchestrator/odin-os && go build -o ./bin/odin ./cmd/odin-os
```

Expected:

```text
All commands pass.
```

Then run the final real operator proof with a fresh `ODIN_ROOT` and report the exact commands and observed sandbox evidence. The implementation worker must choose the exact real `./bin/odin` create/execute/readback command after inspecting the command surface available at implementation time; the closeout is incomplete until that proof includes an operator-visible `executor_evidence` artifact with the sandbox fields.

## Rollout Notes

- No database migration is expected. `worktree_leases`, delegation `worktree_lease_id`, `branch_name`, and run artifacts already exist.
- No deployment feature flag is expected. The change tightens fail-closed behavior for mutating managed-project Workers that already require worktrees.
- Rollback is a code rollback of executor admission and metadata wiring. Existing leases and run artifacts remain valid historical evidence.
- Dirty checkouts must be preserved. Implementation should run in an isolated worktree or commit only the paths listed in this plan.

## Self-Review

- [x] Every design requirement maps to at least one task.
- [x] No placeholder language remains.
- [x] File paths are exact.
- [x] Commands are exact and start with `cd /home/orchestrator/odin-os &&`.
- [x] Test names, function names, types, and metadata keys are consistent across tasks.
- [x] Tasks are independently reviewable.
- [x] Each task ends with verification and commit.
- [x] The plan avoids speculative abstractions and reuses existing leases, metadata, artifacts, projections, and REPL readback.
- [x] The plan does not sneak implementation work into the planning phase.

## Execution Handoff

Execution mode considered: How should this plan be implemented?

Recommended mode: Subagent-Driven.

Assumed mode: Subagent-Driven under noninteractive goal mode.

Rationale: It keeps execution in this session, follows the saved plan task-by-task, and includes spec-compliance plus code-quality review loops.

Execution blocker: the active Goal authorizes brainstorming and writing-plans only. Starting implementation would expand this Goal from design/planning into code execution, so this plan is ready for `superpowers:subagent-driven-development` in a new explicit execution step.
