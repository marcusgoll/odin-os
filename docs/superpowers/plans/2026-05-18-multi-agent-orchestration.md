# Multi-Agent Orchestration Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use `superpowers:subagent-driven-development` for task-by-task execution or `superpowers:executing-plans` for inline execution. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build a thin `odin work orchestrate` operator flow that plans multi-agent work, materializes bounded child delegations, and blocks shipping-readiness on reviewer and verification evidence.

**Source of Truth:** `docs/superpowers/specs/2026-05-18-multi-agent-orchestration-design.md`

**Architecture:** Keep Work Execution as the authority. Add a small `odin work orchestrate` command layer and jobs/supervision helpers that store orchestration plans on the parent Work Item `artifacts_json`, compile approved slices into existing delegation records, and read status from existing Work Item, Run Attempt, delegation, approval, artifact, and aggregation state.

**Tech Stack:** Go 1.25, SQLite store, existing Odin CLI/lifecycle, `internal/runtime/jobs`, `internal/runtime/supervision`, `internal/runtime/projections`, `internal/cli/commands`.

**Verification Strategy:** TDD through command parser tests, lifecycle command tests, jobs/supervision state tests, projection tests, full Go test/vet/build, and fresh `ODIN_ROOT` `./bin/odin` smoke commands.

**Approval Source:** Active Codex Goal: "Odin-os brainstorming: design Multi-Agent Orchestration with planner, executor, and reviewer roles so problems break down into specs, get implemented in parallel, and validated before shipping."

---

## Scope Check

Proceeding with one plan: operator-facing multi-agent orchestration v1.

This plan is intentionally one slice because the data model, command surface, and review-gate behavior are tightly coupled and can be proven without a live headless executor. It does not implement merge, deploy, publish, external mutation, recursive delegation, or cross-repo orchestration.

## File Map

- Modify: `internal/cli/commands/work.go`
  - Current responsibility: Routes `odin work` subcommands and implements status/start/intake/reconcile/dispatch/execute/retry behavior.
  - Planned change: Route `orchestrate` to a focused helper and include it in usage.

- Create: `internal/cli/commands/work_orchestrate.go`
  - Responsibility: Parse and run `odin work orchestrate plan|start|status|review` through injected jobs/supervision services.
  - Used by: `RunWork`, lifecycle top-level command tests.

- Create: `internal/cli/commands/work_orchestrate_test.go`
  - Covers: CLI parsing, usage, JSON output, fail-closed validation, and command-level plan/status behavior with local SQLite.

- Modify: `internal/app/lifecycle/run.go`
  - Current responsibility: Wires top-level `odin` commands to initialized app services.
  - Planned change: Inject the existing job service and supervision service into `RunWork` so `odin work orchestrate` uses the real lifecycle wiring.

- Modify: `internal/app/lifecycle/run_test.go`
  - Covers: Real top-level `Run(ctx, root, []string{"work", "orchestrate", "plan", "--project", "alpha", "--objective", "Ship feature", "--json"})` paths.

- Create: `internal/runtime/jobs/orchestration_plan.go`
  - Responsibility: Create, load, version, approve, and validate parent Work Items with `work_kind=orchestration_plan` and `orchestration_plan` artifacts in `artifacts_json`.
  - Used by: CLI command, supervision materialization, tests.

- Create: `internal/runtime/jobs/orchestration_plan_test.go`
  - Covers: plan artifact persistence, versioning, approval/admission flags, write-scope conflict validation, missing reviewer/verification failures, and immutable plan readback.

- Modify: `internal/runtime/supervision/swarm.go`
  - Current responsibility: Plans/materializes companion swarm child delegations and enforces budget/recursive constraints.
  - Planned change: Add a plan-to-delegation adapter for approved orchestration plan slices that reuses existing `PlanSwarm`/`MaterializeSwarm` behavior.

- Create: `internal/runtime/supervision/orchestration_test.go`
  - Covers: approved orchestration plans materialize child delegations, disjoint slices can share a wave, overlapping write scopes block admission, and reviewer children use `review_gate`.

- Modify: `internal/runtime/supervision/aggregate.go`
  - Current responsibility: Aggregates delegation result artifacts by convergence mode and updates parent Work Item state.
  - Planned change: Ensure review-gated orchestration parents set a clear shipping-gate artifact and keep parent blocked on missing reviewer output, missing child artifacts, unresolved risks, or missing verification evidence.

- Modify: `internal/runtime/supervision/aggregate_test.go`
  - Covers: shipping gate blocked and approved outcomes for orchestration plans.

- Modify: `internal/runtime/projections/projections.go`
  - Current responsibility: Builds Work Item, agenda, overview, and companion swarm projections from existing runtime state.
  - Planned change: Include orchestration parent details such as plan version, wave counts, reviewer state, and shipping gate summary in existing projection structs.

- Create: `internal/runtime/projections/orchestration_test.go`
  - Covers: status/readback projection uses existing parent task, child delegations, approval, artifact, and aggregation state.

## Task 1: Add Orchestration Plan Artifact Support

**Purpose:** Give Odin a durable parent Work Item shape for orchestration plans without adding a new table or runtime authority.

**Files:**
- Create: `internal/runtime/jobs/orchestration_plan.go`
- Create: `internal/runtime/jobs/orchestration_plan_test.go`

**Acceptance Criteria:**
- [ ] A plan creates a parent Work Item with `work_kind=orchestration_plan`.
- [ ] The parent Work Item stores an `orchestration_plan` artifact in `artifacts_json`.
- [ ] Plan artifacts include objective, project key, acceptance criteria, child slices, write scopes, waves, verification commands, reviewer criteria, approval state, and version.
- [ ] Missing reviewer, missing verification command, missing child budget, and overlapping same-wave write scopes fail closed before materialization.
- [ ] Updating a plan appends a new immutable plan version rather than overwriting the previous one.

- [ ] **Step 1: Write the failing tests**

Add `internal/runtime/jobs/orchestration_plan_test.go` with these test names:

```go
func TestCreateOrchestrationPlanStoresParentWorkItemArtifact(t *testing.T)
func TestCreateOrchestrationPlanRejectsMissingReviewerAndVerification(t *testing.T)
func TestCreateOrchestrationPlanRejectsOverlappingSameWaveWriteScopes(t *testing.T)
func TestUpdateOrchestrationPlanAppendsNewVersion(t *testing.T)
```

Key assertions:

```go
if plan.Task.WorkKind != "orchestration_plan" {
	t.Fatalf("WorkKind = %q, want orchestration_plan", plan.Task.WorkKind)
}
if plan.Artifact.Type != "orchestration_plan" || plan.Artifact.Version != 1 {
	t.Fatalf("plan artifact = %+v, want orchestration_plan version 1", plan.Artifact)
}
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/jobs -run 'Test(Create|Update)OrchestrationPlan' -count=1
```

Expected:

```text
FAIL because orchestration plan types and methods do not exist.
```

- [ ] **Step 3: Implement the minimal change**

Create `internal/runtime/jobs/orchestration_plan.go` with:

```go
const OrchestrationPlanWorkKind = "orchestration_plan"
const OrchestrationPlanArtifactType = "orchestration_plan"

type OrchestrationPlanArtifact struct {
	Type                 string                     `json:"type"`
	Version              int                        `json:"version"`
	Objective            string                     `json:"objective"`
	ProjectKey           string                     `json:"project_key"`
	AcceptanceCriteria   []string                   `json:"acceptance_criteria"`
	ChildSlices          []OrchestrationChildSlice  `json:"child_slices"`
	VerificationCommands []string                   `json:"verification_commands"`
	Reviewer             OrchestrationReviewer      `json:"reviewer"`
	ApprovalState        string                     `json:"approval_state"`
	CreatedAt            string                     `json:"created_at"`
}
```

Add `Service.CreateOrchestrationPlan`, `Service.UpdateOrchestrationPlan`, `Service.LoadOrchestrationPlan`, and validation helpers. Persist artifacts by reading and writing the existing `tasks.artifacts_json` through current store update helpers; add a narrow store helper only if existing update methods cannot preserve unrelated fields safely.

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/jobs -run 'Test(Create|Update)OrchestrationPlan' -count=1
```

Expected:

```text
ok  	odin-os/internal/runtime/jobs
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/jobs ./internal/store/sqlite -count=1
```

Expected:

```text
ok results for both packages.
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/odin-os && git status --short
cd /home/orchestrator/odin-os && git add internal/runtime/jobs/orchestration_plan.go internal/runtime/jobs/orchestration_plan_test.go
cd /home/orchestrator/odin-os && git commit -m "feat: persist orchestration plan artifacts"
```

## Task 2: Add `odin work orchestrate plan` And `status`

**Purpose:** Expose plan creation and readback through the real operator surface before any child execution exists.

**Files:**
- Modify: `internal/cli/commands/work.go`
- Create: `internal/cli/commands/work_orchestrate.go`
- Create: `internal/cli/commands/work_orchestrate_test.go`
- Modify: `internal/app/lifecycle/run.go`
- Modify: `internal/app/lifecycle/run_test.go`

**Acceptance Criteria:**
- [ ] `odin work orchestrate plan --project alpha --objective "Ship feature" --json` creates an orchestration parent Work Item and returns task key, plan version, approval state, and blocked/admission reason when applicable.
- [ ] `odin work orchestrate status --task orchestration-plan-ship-feature --json` reads the parent Work Item and plan artifact without launching children.
- [ ] Missing objective, missing project, unknown task, and unknown orchestrate subcommand fail closed with clear errors.
- [ ] Top-level lifecycle routing proves the command is reachable through `Run`.

- [ ] **Step 1: Write the failing tests**

Add `internal/cli/commands/work_orchestrate_test.go`:

```go
func TestRunWorkOrchestratePlanCreatesReviewablePlan(t *testing.T)
func TestRunWorkOrchestrateStatusReadsPlanArtifact(t *testing.T)
func TestRunWorkOrchestrateRejectsMissingObjective(t *testing.T)
```

Add `internal/app/lifecycle/run_test.go`:

```go
func TestRunWorkOrchestratePlanUsesCanonicalCommandPath(t *testing.T)
```

Assert JSON fields:

```go
if payload["work_kind"] != "orchestration_plan" {
	t.Fatalf("work_kind = %#v, want orchestration_plan", payload["work_kind"])
}
if payload["plan_version"] != float64(1) {
	t.Fatalf("plan_version = %#v, want 1", payload["plan_version"])
}
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/cli/commands ./internal/app/lifecycle -run 'TestRunWorkOrchestrate' -count=1
```

Expected:

```text
FAIL because work orchestrate is not routed.
```

- [ ] **Step 3: Implement the minimal change**

Modify `internal/cli/commands/work.go`:

```go
const workUsage = "usage: odin work status [--json]|profiles|start --project PROJECT --title TITLE [--intent read_only|mutation|governance|destructive]|intake --project PROJECT [--dry-run]|reconcile --project PROJECT|dispatch [--task TASK] [--json]|execute --task TASK [--json]|retry --task TASK [--json]|orchestrate plan --project PROJECT --objective OBJECTIVE [--json]|orchestrate start --from-plan TASK [--json]|orchestrate status --task TASK [--json]|orchestrate review --task TASK [--json]"
```

Route:

```go
case "orchestrate":
	return runWorkOrchestrate(ctx, store, projectRegistry, args[1:], stdout, options...)
```

Create `internal/cli/commands/work_orchestrate.go` with command parsing and output structs. Keep all mutation behind `jobs.Service.CreateOrchestrationPlan`. In `internal/app/lifecycle/run.go`, ensure `commands.WorkOptions` carries the initialized `jobs.Service` already created by lifecycle.

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/cli/commands ./internal/app/lifecycle -run 'TestRunWorkOrchestrate' -count=1
```

Expected:

```text
ok results for both packages.
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/cli/commands ./internal/app/lifecycle ./internal/runtime/jobs -count=1
```

Expected:

```text
ok results for all packages.
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/odin-os && git status --short
cd /home/orchestrator/odin-os && git add internal/cli/commands/work.go internal/cli/commands/work_orchestrate.go internal/cli/commands/work_orchestrate_test.go internal/app/lifecycle/run.go internal/app/lifecycle/run_test.go
cd /home/orchestrator/odin-os && git commit -m "feat: add work orchestrate planning command"
```

## Task 3: Materialize Approved Plans Into Existing Delegations

**Purpose:** Turn an approved orchestration plan into child delegations and child Work Items through existing supervision/delegation machinery.

**Files:**
- Modify: `internal/runtime/supervision/swarm.go`
- Create: `internal/runtime/supervision/orchestration_test.go`
- Modify: `internal/cli/commands/work_orchestrate.go`
- Modify: `internal/cli/commands/work_orchestrate_test.go`

**Acceptance Criteria:**
- [ ] `odin work orchestrate start --from-plan orchestration-plan-ship-feature --json` materializes child delegations under the parent Work Item.
- [ ] Child slices compile to existing delegation records with action class, action key, role, wave, mutation mode, convergence mode, artifact target, and executor.
- [ ] Independent slices may share a wave.
- [ ] Overlapping same-wave write scopes block start.
- [ ] Recursive child delegation remains denied.
- [ ] Mutation/governance/destructive intents continue through existing admission and approval behavior.

- [ ] **Step 1: Write the failing tests**

Add `internal/runtime/supervision/orchestration_test.go`:

```go
func TestMaterializeOrchestrationPlanCreatesChildDelegations(t *testing.T)
func TestMaterializeOrchestrationPlanBlocksOverlappingSameWaveWriteScopes(t *testing.T)
func TestMaterializeOrchestrationPlanRequiresApprovedPlan(t *testing.T)
```

Extend `internal/cli/commands/work_orchestrate_test.go`:

```go
func TestRunWorkOrchestrateStartMaterializesDelegations(t *testing.T)
func TestRunWorkOrchestrateStartRejectsUnapprovedPlan(t *testing.T)
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/supervision ./internal/cli/commands -run 'Test(MaterializeOrchestrationPlan|RunWorkOrchestrateStart)' -count=1
```

Expected:

```text
FAIL because orchestration plan materialization is not implemented.
```

- [ ] **Step 3: Implement the minimal change**

Add a supervision adapter that accepts a loaded `jobs.OrchestrationPlanArtifact` and returns the existing `PlanSwarm`/`MaterializeSwarm` structures. Use `review_gate` convergence when the plan has executor children plus a reviewer child. Do not add a new table or queue.

Add `start` command handling in `work_orchestrate.go` that:

1. loads the parent task and latest plan artifact,
2. validates `ApprovalState == "approved"`,
3. calls supervision materialization,
4. returns parent task, child delegation count, convergence mode, and blocked reason.

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/supervision ./internal/cli/commands -run 'Test(MaterializeOrchestrationPlan|RunWorkOrchestrateStart)' -count=1
```

Expected:

```text
ok results for both packages.
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/supervision ./internal/runtime/jobs ./internal/cli/commands ./internal/app/lifecycle -count=1
```

Expected:

```text
ok results for all packages.
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/odin-os && git status --short
cd /home/orchestrator/odin-os && git add internal/runtime/supervision/swarm.go internal/runtime/supervision/orchestration_test.go internal/cli/commands/work_orchestrate.go internal/cli/commands/work_orchestrate_test.go
cd /home/orchestrator/odin-os && git commit -m "feat: materialize orchestration plans"
```

## Task 4: Add Reviewer Gate And Shipping Readback

**Purpose:** Make the reviewer role a hard gate for shipping-readiness and expose the result through existing status/readback paths.

**Files:**
- Modify: `internal/runtime/supervision/aggregate.go`
- Modify: `internal/runtime/supervision/aggregate_test.go`
- Modify: `internal/runtime/projections/projections.go`
- Create: `internal/runtime/projections/orchestration_test.go`
- Modify: `internal/cli/commands/work_orchestrate.go`
- Modify: `internal/cli/commands/work_orchestrate_test.go`

**Acceptance Criteria:**
- [ ] Review-gated orchestration stays blocked when reviewer output is missing.
- [ ] Review-gated orchestration stays blocked when child result artifacts are incomplete.
- [ ] Review-gated orchestration stays blocked when verification evidence is missing.
- [ ] Review-gated orchestration stays blocked when unresolved risks are present.
- [ ] `odin work orchestrate review --task orchestration-plan-ship-feature --json` records reviewer output as an existing delegation result artifact and triggers aggregation.
- [ ] `odin work orchestrate status --task orchestration-plan-ship-feature --json` reports plan version, child counts, reviewer state, verification state, shipping gate state, and terminal reason.

- [ ] **Step 1: Write the failing tests**

Extend `internal/runtime/supervision/aggregate_test.go`:

```go
func TestAggregateOrchestrationReviewGateBlocksWithoutVerificationEvidence(t *testing.T)
func TestAggregateOrchestrationReviewGateReportsShippingReadyWhenReviewerApproves(t *testing.T)
```

Add `internal/runtime/projections/orchestration_test.go`:

```go
func TestOrchestrationProjectionIncludesReviewerAndShippingGate(t *testing.T)
```

Extend `internal/cli/commands/work_orchestrate_test.go`:

```go
func TestRunWorkOrchestrateReviewBlocksOnUnresolvedRisks(t *testing.T)
func TestRunWorkOrchestrateStatusReportsShippingGate(t *testing.T)
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/supervision ./internal/runtime/projections ./internal/cli/commands -run 'Test(AggregateOrchestration|OrchestrationProjection|RunWorkOrchestrate(Review|Status))' -count=1
```

Expected:

```text
FAIL because orchestration reviewer and shipping-gate readback are not implemented.
```

- [ ] **Step 3: Implement the minimal change**

Update aggregation to recognize orchestration reviewer result envelopes and emit a shipping-gate summary in the parent task artifact payload. Use existing terminal reasons:

- `swarm_results_pending`
- `swarm_review_gate_pending_verifier`
- `swarm_unresolved_risks`
- `orchestration_verification_missing`
- `orchestration_shipping_ready`

Add projection fields through existing projection structs rather than a new projection service. Add `review` command handling that records a reviewer result artifact through existing delegation artifact APIs.

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/supervision ./internal/runtime/projections ./internal/cli/commands -run 'Test(AggregateOrchestration|OrchestrationProjection|RunWorkOrchestrate(Review|Status))' -count=1
```

Expected:

```text
ok results for all packages.
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/supervision ./internal/runtime/projections ./internal/cli/commands ./internal/app/lifecycle -count=1
```

Expected:

```text
ok results for all packages.
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/odin-os && git status --short
cd /home/orchestrator/odin-os && git add internal/runtime/supervision/aggregate.go internal/runtime/supervision/aggregate_test.go internal/runtime/projections/projections.go internal/runtime/projections/orchestration_test.go internal/cli/commands/work_orchestrate.go internal/cli/commands/work_orchestrate_test.go
cd /home/orchestrator/odin-os && git commit -m "feat: gate orchestration shipping on review"
```

## Task 5: Prove Real Operator Path And Harden Documentation

**Purpose:** Prove the feature through the real repo-local binary and document the operator contract without claiming live executor readiness beyond what is proven.

**Files:**
- Modify: `docs/contracts/work-execution-state.md`
- Modify: `docs/contracts/companion-swarm-orchestration.md`
- Create: `docs/operations/multi-agent-orchestration.md`
- Modify: `docs/superpowers/specs/2026-05-18-multi-agent-orchestration-design.md`

**Acceptance Criteria:**
- [ ] Contracts mention `odin work orchestrate` as a thin work-execution surface over existing Work Item, Run Attempt, delegation, approval, and artifact authority.
- [ ] Operations doc includes plan/start/status/review examples, proof expectations, and non-goals.
- [ ] Real `./bin/odin` smoke proves plan and status on a fresh `ODIN_ROOT`.
- [ ] Final report separates proven deterministic/local behavior from unproven live headless executor behavior.

- [ ] **Step 1: Write the doc/proof checks**

Use the existing `rg`-based documentation proof in this task as the narrow check. Do not add a new script unless implementation adds a broader docs-test convention in the touched docs area.

Expected doc strings:

```text
odin work orchestrate plan
shipping-ready is a projection over evidence
no parallel orchestration engine
```

- [ ] **Step 2: Run the narrow doc/proof check and confirm failure**

Run:

```bash
cd /home/orchestrator/odin-os && rg -n 'odin work orchestrate plan|shipping-ready is a projection over evidence|no parallel orchestration engine' docs/contracts docs/operations docs/superpowers/specs/2026-05-18-multi-agent-orchestration-design.md
```

Expected:

```text
The command exits nonzero because at least one required docs/proof string is missing before documentation is updated.
```

- [ ] **Step 3: Implement the documentation and smoke path**

Update the contract docs and add `docs/operations/multi-agent-orchestration.md`. Keep docs clear that v1 can be proven with deterministic fake/local paths and that live `codex_headless` execution is a separate readiness claim.

- [ ] **Step 4: Run the narrow check and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os && rg -n 'odin work orchestrate plan|shipping-ready is a projection over evidence|no parallel orchestration engine' docs/contracts docs/operations docs/superpowers/specs/2026-05-18-multi-agent-orchestration-design.md
```

Expected:

```text
All three strings are found in appropriate docs.
```

- [ ] **Step 5: Run repo-owned proof**

Run:

```bash
cd /home/orchestrator/odin-os && make build
cd /home/orchestrator/odin-os && ODIN_ROOT="$(mktemp -d)" ./bin/odin work orchestrate plan --project odin-core --objective "Prove multi-agent orchestration smoke path" --json
cd /home/orchestrator/odin-os && ODIN_ROOT="$(mktemp -d)" ./bin/odin work orchestrate status --task orchestration-plan-prove-multi-agent-orchestration-smoke-path --json
```

Expected:

```text
make build passes; plan command returns JSON with work_kind=orchestration_plan; status command returns JSON readback for the created parent task when run against the same ODIN_ROOT.
```

If the two smoke commands need the same temporary root, run them in one shell:

```bash
cd /home/orchestrator/odin-os && tmp_root="$(mktemp -d)" && ODIN_ROOT="$tmp_root" ./bin/odin work orchestrate plan --project odin-core --objective "Prove multi-agent orchestration smoke path" --json && ODIN_ROOT="$tmp_root" ./bin/odin work orchestrate status --task orchestration-plan-prove-multi-agent-orchestration-smoke-path --json
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/odin-os && git status --short
cd /home/orchestrator/odin-os && git add docs/contracts/work-execution-state.md docs/contracts/companion-swarm-orchestration.md docs/operations/multi-agent-orchestration.md docs/superpowers/specs/2026-05-18-multi-agent-orchestration-design.md
cd /home/orchestrator/odin-os && git commit -m "docs: document multi-agent orchestration operations"
```

## Final Verification

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/cli/commands ./internal/app/lifecycle ./internal/runtime/jobs ./internal/runtime/supervision ./internal/runtime/projections -count=1
cd /home/orchestrator/odin-os && go test ./...
cd /home/orchestrator/odin-os && go vet ./...
cd /home/orchestrator/odin-os && make build
cd /home/orchestrator/odin-os && tmp_root="$(mktemp -d)" && ODIN_ROOT="$tmp_root" ./bin/odin work orchestrate plan --project odin-core --objective "Prove multi-agent orchestration smoke path" --json && ODIN_ROOT="$tmp_root" ./bin/odin work orchestrate status --task orchestration-plan-prove-multi-agent-orchestration-smoke-path --json
```

Expected:

```text
All commands pass. The real ./bin/odin smoke shows a durable orchestration plan and status readback from the same fresh ODIN_ROOT.
```

## Rollout And Migration Notes

- No database migration is planned for v1 because plan versions live in existing `tasks.artifacts_json` and child outputs use existing delegation/run artifacts.
- No feature flag is required for a new CLI subcommand before publication.
- No live external executor, merge, deploy, publish, or mutation path is enabled by this plan.
- Rollback is removal of the new command routing and helper methods before release; persisted v1 plan artifacts remain inert Work Item artifact JSON if the command is removed.

## Self-Review Checklist

- [x] Every requirement maps to at least one task.
- [x] No placeholder language remains.
- [x] File paths are exact.
- [x] Commands are exact and start with `cd /home/orchestrator/odin-os &&`.
- [x] Test names, function names, types, and properties are consistent across tasks.
- [x] Tasks are independently reviewable.
- [x] Each task ends with verification and commit.
- [x] The plan avoids speculative abstractions.
- [x] The plan does not sneak implementation work into the planning phase.

## Execution Handoff

Recommended execution mode: Subagent-Driven, using `superpowers:subagent-driven-development`, because the tasks are commit-sized and have distinct file ownership after Task 1 establishes the shared plan artifact contract. Use fresh worker context per task and review between tasks.
