# Curated Capabilities Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use `superpowers:subagent-driven-development` for task-by-task execution or `superpowers:executing-plans` for inline execution. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build the first Curated Capabilities slice for Odin-OS: metadata, discovery, dry-run-safe software-work capabilities, and operator proof.

**Source of Truth:** `docs/superpowers/specs/2026-05-18-curated-capabilities-design.md`

**Architecture:** Extend the existing capability gateway, builtin tool descriptors, CLI, HTTP handler, and invocation envelope. The first implementation slice exposes four curated software-work capabilities as policy-aware, dry-run-safe descriptors and invocations; live PR writes and arbitrary external API calls remain blocked.

**Tech Stack:** Go, Odin registry/capability gateway, builtin tool catalog, HTTP handlers, lifecycle CLI, SQLite-backed run evidence where already available.

**Verification Strategy:** Use focused Go tests for registry/capability/HTTP/CLI behavior, build `bin/odin`, then run real repo-local Odin commands against a temporary `ODIN_ROOT`.

**Approval Source:** Active Codex Goal: Brainstorm and produce an Odin-OS design/spec for Curated Capabilities: edit code, run tests, create PRs, and call APIs, with tool quality prioritized over tool quantity.

---

## Scope Check

Proceeding with one plan: curated capability discovery plus dry-run-safe software-work invocation.

This plan intentionally does not implement live PR creation, arbitrary shell execution, arbitrary HTTP execution, production deployment, or autonomous merge. Those would be separate follow-up slices after the curated metadata, policy, and proof path exist.

## File Map

- Modify: `internal/registry/types.go`
  - Current responsibility: shared registry manifest/frontmatter/item types.
  - Planned change: add curation metadata fields used by descriptors and builtin tools.

- Modify: `internal/core/capabilities/types.go`
  - Current responsibility: capability snapshot, cards, invocation request/response, and run envelope types.
  - Planned change: expose curation metadata on `CapabilityCard`, artifacts, and run envelopes.

- Modify: `internal/core/capabilities/service.go`
  - Current responsibility: clone active capability snapshots.
  - Planned change: clone new curation metadata safely.

- Modify: `internal/core/capabilities/tools.go`
  - Current responsibility: convert builtin tool definitions into descriptors and invoke builtin tools.
  - Planned change: copy curation metadata from builtin definitions, preserve it in invoke output, and add helper filtering support.

- Modify: `internal/tools/catalog/types.go`
  - Current responsibility: builtin tool card/definition/result model.
  - Planned change: add curation metadata and structured run-evidence fields to builtin tool definitions/results.

- Modify: `internal/tools/catalog/builtin.go`
  - Current responsibility: builtin tool definitions and simple handlers.
  - Planned change: add `code.edit`, `tests.run`, `pull_request.create`, and `api.call` as curated software-work builtin tools with safe dry-run or blocked behavior.

- Modify: `internal/core/capabilities/gateway.go`
  - Current responsibility: list, show, invoke, policy enforcement, and run lookup.
  - Planned change: support curated filtering without changing default list behavior.

- Modify: `internal/api/http/capabilities.go`
  - Current responsibility: HTTP capability list/show/invoke/run routes.
  - Planned change: support `?curated=true`, return curation fields, and preserve run evidence fields.

- Modify: `internal/app/lifecycle/run.go`
  - Current responsibility: top-level `odin` command routing and `odin capabilities list/show`.
  - Planned change: add `--curated` list filtering and curation fields in JSON and text readback.

- Test: `internal/core/capabilities/tools_test.go`
  - Covers: builtin descriptor curation metadata and curated invocation output.

- Test: `internal/core/capabilities/gateway_test.go`
  - Covers: curated filtering and policy-preserving invocation behavior.

- Test: `internal/api/http/capabilities_test.go`
  - Covers: HTTP curated filtering and JSON fields.

- Test: `internal/app/lifecycle/run_test.go`
  - Covers: real CLI `odin capabilities list --curated --json` and `show` readback.

## Task 1: Add Curation Metadata To Capability Types

**Purpose:** Give Odin a typed way to distinguish curated, provisional, blocked, and authored-only capabilities without overloading existing status strings.

**Files:**
- Modify: `internal/registry/types.go`
- Modify: `internal/core/capabilities/types.go`
- Modify: `internal/core/capabilities/service.go`
- Modify: `internal/tools/catalog/types.go`
- Test: `internal/core/capabilities/tools_test.go`

**Acceptance Criteria:**
- [ ] Registry and builtin descriptors can carry `curation_status`, `quality_level`, `risk_class`, `proof_requirements`, `preferred_for`, `blocked_reason`, and `replacement`.
- [ ] Snapshot cloning preserves all curation fields.
- [ ] Existing descriptors without curation metadata remain valid.

- [ ] **Step 1: Write the failing test**

Add `TestBuiltinToolDescriptorsExposeCurationMetadata` to `internal/core/capabilities/tools_test.go`.

Expected assertions:

```go
if descriptor.Curation.Status != "curated" {
    t.Fatalf("descriptor.Curation.Status = %q, want curated", descriptor.Curation.Status)
}
if descriptor.Curation.QualityLevel != "runtime_proven" {
    t.Fatalf("descriptor.Curation.QualityLevel = %q, want runtime_proven", descriptor.Curation.QualityLevel)
}
if descriptor.Curation.RiskClass != "read_only" {
    t.Fatalf("descriptor.Curation.RiskClass = %q, want read_only", descriptor.Curation.RiskClass)
}
if !slices.Contains(descriptor.Curation.ProofRequirements, "operator_readback") {
    t.Fatalf("descriptor.Curation.ProofRequirements = %+v, want operator_readback", descriptor.Curation.ProofRequirements)
}
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && go test ./internal/core/capabilities -run TestBuiltinToolDescriptorsExposeCurationMetadata -count=1
```

Expected:

```text
FAIL because curation fields do not exist or are empty.
```

- [ ] **Step 3: Implement the minimal change**

Add a `CurationMetadata` struct in `internal/registry/types.go`, add it to `Frontmatter` and `Item`, mirror it in `catalog.ToolDefinition`, copy it in `BuiltinToolDescriptors`, and clone it in `cloneDescriptor`.

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && go test ./internal/core/capabilities -run TestBuiltinToolDescriptorsExposeCurationMetadata -count=1
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && go test ./internal/core/capabilities ./internal/tools/catalog -count=1
```

Expected:

```text
PASS
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && git status --short
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && git add internal/registry/types.go internal/core/capabilities/types.go internal/core/capabilities/service.go internal/tools/catalog/types.go internal/core/capabilities/tools.go internal/core/capabilities/tools_test.go
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && git commit -m "feat: add capability curation metadata"
```

## Task 2: Add Curated Software-Work Builtin Capabilities

**Purpose:** Expose the four v1 curated software-work capabilities as concrete descriptors with safe behavior.

**Files:**
- Modify: `internal/tools/catalog/builtin.go`
- Test: `internal/core/capabilities/tools_test.go`

**Acceptance Criteria:**
- [ ] `code.edit`, `tests.run`, `pull_request.create`, and `api.call` appear as `curated` builtin tool descriptors.
- [ ] `code.edit` and `pull_request.create` default to dry-run/blocked evidence unless Work Item-backed execution exists.
- [ ] `tests.run` accepts only declared repo-owned command keys in this slice and returns dry-run evidence.
- [ ] `api.call` accepts only declared fixture/read-only operation keys in this slice.

- [ ] **Step 1: Write the failing test**

Add `TestCuratedSoftwareWorkBuiltinDescriptors` to `internal/core/capabilities/tools_test.go`.

Expected assertions:

```go
for _, key := range []string{"code.edit", "tests.run", "pull_request.create", "api.call"} {
    descriptor, ok := descriptors[key]
    if !ok { t.Fatalf("missing %s", key) }
    if descriptor.Curation.Status != "curated" {
        t.Fatalf("%s curation status = %q, want curated", key, descriptor.Curation.Status)
    }
    if descriptor.InputSchema.Type != "object" {
        t.Fatalf("%s input schema type = %q, want object", key, descriptor.InputSchema.Type)
    }
    if descriptor.OutputSchema.Type != "object" {
        t.Fatalf("%s output schema type = %q, want object", key, descriptor.OutputSchema.Type)
    }
}
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && go test ./internal/core/capabilities -run TestCuratedSoftwareWorkBuiltinDescriptors -count=1
```

Expected:

```text
FAIL because the four curated software-work descriptors are missing.
```

- [ ] **Step 3: Implement the minimal change**

Add four builtin definitions in `internal/tools/catalog/builtin.go` with typed object schemas, curation metadata, risk class, proof requirements, and safe handlers returning structured evidence. Do not call git, GitHub, shell, or arbitrary HTTP in this task.

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && go test ./internal/core/capabilities -run TestCuratedSoftwareWorkBuiltinDescriptors -count=1
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && go test ./internal/core/capabilities ./internal/tools/catalog -count=1
```

Expected:

```text
PASS
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && git status --short
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && git add internal/tools/catalog/builtin.go internal/core/capabilities/tools_test.go
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && git commit -m "feat: add curated software work capabilities"
```

## Task 3: Add Curated Filtering And Operator Readback

**Purpose:** Let operators ask for the curated tool set directly without confusing authored inventory with proven software-work tools.

**Files:**
- Modify: `internal/core/capabilities/gateway.go`
- Modify: `internal/api/http/capabilities.go`
- Modify: `internal/app/lifecycle/run.go`
- Test: `internal/core/capabilities/gateway_test.go`
- Test: `internal/api/http/capabilities_test.go`
- Test: `internal/app/lifecycle/run_test.go`

**Acceptance Criteria:**
- [ ] `Gateway.ListCuratedCapabilities(kind, scope)` returns only descriptors with curated or provisional curation status.
- [ ] `GET /capabilities?curated=true` returns only curated/provisional cards with curation fields.
- [ ] `odin capabilities list --curated --json` returns source, plugin model, count, cards, and curation fields.
- [ ] `odin capabilities show code.edit --json` includes curation fields.

- [ ] **Step 1: Write the failing tests**

Add:

- `TestGatewayListsOnlyCuratedCapabilities`
- `TestCapabilitiesHandlerListsCuratedCapabilities`
- `TestRunCapabilitiesListCuratedJSON`
- `TestRunCapabilitiesShowIncludesCurationJSON`

- [ ] **Step 2: Run the narrow tests and confirm failure**

Run:

```bash
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && go test ./internal/core/capabilities ./internal/api/http ./internal/app/lifecycle -run 'Test(GatewayListsOnlyCuratedCapabilities|CapabilitiesHandlerListsCuratedCapabilities|RunCapabilitiesListCuratedJSON|RunCapabilitiesShowIncludesCurationJSON)' -count=1
```

Expected:

```text
FAIL because curated filtering and curation JSON fields are not implemented.
```

- [ ] **Step 3: Implement the minimal change**

Add curated filtering to `internal/core/capabilities/gateway.go`, parse `curated=true` in the HTTP handler, parse `--curated` in CLI list args, and add curation fields to capability card and descriptor response views.

- [ ] **Step 4: Run the narrow tests and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && go test ./internal/core/capabilities ./internal/api/http ./internal/app/lifecycle -run 'Test(GatewayListsOnlyCuratedCapabilities|CapabilitiesHandlerListsCuratedCapabilities|RunCapabilitiesListCuratedJSON|RunCapabilitiesShowIncludesCurationJSON)' -count=1
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && go test ./internal/core/capabilities ./internal/api/http ./internal/app/lifecycle -count=1
```

Expected:

```text
PASS
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && git status --short
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && git add internal/core/capabilities/gateway.go internal/api/http/capabilities.go internal/app/lifecycle/run.go internal/core/capabilities/gateway_test.go internal/api/http/capabilities_test.go internal/app/lifecycle/run_test.go
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && git commit -m "feat: expose curated capability readback"
```

## Task 4: Preserve Curated Invocation Evidence

**Purpose:** Ensure direct curated invocations return structured evidence instead of vague success strings.

**Files:**
- Modify: `internal/tools/catalog/types.go`
- Modify: `internal/core/capabilities/types.go`
- Modify: `internal/core/capabilities/tools.go`
- Test: `internal/core/capabilities/tools_test.go`

**Acceptance Criteria:**
- [ ] Curated builtin invocation output includes capability id, curation status, quality level, risk class, policy outcome, dry-run flag, and blocked reason when applicable.
- [ ] Mutating curated tools without Work Item-backed authority return blocked or dry-run evidence, not live mutation.
- [ ] Approval-required tools still block before handler invocation.

- [ ] **Step 1: Write the failing test**

Add `TestInvokeCuratedBuiltinToolReturnsEvidenceEnvelope` to `internal/core/capabilities/tools_test.go`.

Expected assertions:

```go
response, err := InvokeBuiltinToolCapability(context.Background(), definitions, request, descriptor)
if err != nil {
    t.Fatalf("InvokeBuiltinToolCapability() error = %v", err)
}
if response.Status != "blocked" {
    t.Fatalf("response.Status = %q, want blocked", response.Status)
}
if !bytes.Contains(response.Output, []byte(`"curation_status":"curated"`)) {
    t.Fatalf("response.Output = %s, want curated curation status", string(response.Output))
}
if !bytes.Contains(response.Output, []byte(`"dry_run":true`)) {
    t.Fatalf("response.Output = %s, want dry_run true", string(response.Output))
}
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && go test ./internal/core/capabilities -run TestInvokeCuratedBuiltinToolReturnsEvidenceEnvelope -count=1
```

Expected:

```text
FAIL because curated evidence fields are missing from invocation output.
```

- [ ] **Step 3: Implement the minimal change**

Extend `catalog.StructuredResult` or add a nested evidence struct, then marshal that evidence from `InvokeBuiltinToolCapability`. Keep existing output fields for compatibility.

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && go test ./internal/core/capabilities -run TestInvokeCuratedBuiltinToolReturnsEvidenceEnvelope -count=1
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && go test ./internal/core/capabilities ./internal/tools/catalog -count=1
```

Expected:

```text
PASS
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && git status --short
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && git add internal/tools/catalog/types.go internal/core/capabilities/types.go internal/core/capabilities/tools.go internal/core/capabilities/tools_test.go
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && git commit -m "feat: preserve curated capability invocation evidence"
```

## Task 5: Prove The Real Odin Operator Path

**Purpose:** Finish with repo-owned tests, a build, and actual `odin` command proof against an isolated runtime root.

**Files:**
- Test: `internal/app/lifecycle/run_test.go`
- Test: `internal/api/http/capabilities_test.go`
- Test: `internal/core/capabilities/tools_test.go`

**Acceptance Criteria:**
- [ ] Focused capability tests pass.
- [ ] `make build` produces `bin/odin`.
- [ ] Real `./bin/odin capabilities list --curated --json` shows the four curated capabilities.
- [ ] Real `./bin/odin capabilities show code.edit --json` shows curation metadata and safe mutation boundary.

- [ ] **Step 1: Add any missing operator proof assertions**

If earlier tasks did not cover the exact CLI JSON shape, add a focused assertion to `internal/app/lifecycle/run_test.go` for `--curated --json`.

- [ ] **Step 2: Run focused tests**

Run:

```bash
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && go test ./internal/core/capabilities ./internal/api/http ./internal/app/lifecycle -count=1
```

Expected:

```text
PASS
```

- [ ] **Step 3: Build Odin**

Run:

```bash
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && make build
```

Expected:

```text
PASS and bin/odin exists.
```

- [ ] **Step 4: Run real Odin curated list proof**

Run:

```bash
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && ODIN_ROOT="$(mktemp -d)" ./bin/odin capabilities list --curated --json
```

Expected:

```text
JSON output includes code.edit, tests.run, pull_request.create, and api.call with curated curation status.
```

- [ ] **Step 5: Run real Odin descriptor proof**

Run:

```bash
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && ODIN_ROOT="$(mktemp -d)" ./bin/odin capabilities show code.edit --json
```

Expected:

```text
JSON output includes curation metadata, risk class workspace_mutation, and implementation kind builtin_tool.
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && git status --short
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && git add internal/app/lifecycle/run_test.go internal/api/http/capabilities_test.go internal/core/capabilities/tools_test.go
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && git commit -m "test: prove curated capabilities operator path"
```

## Final Verification

Run:

```bash
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && go test ./internal/core/capabilities ./internal/api/http ./internal/app/lifecycle -count=1
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && make build
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && ODIN_ROOT="$(mktemp -d)" ./bin/odin capabilities list --curated --json
cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && ODIN_ROOT="$(mktemp -d)" ./bin/odin capabilities show code.edit --json
```

Expected:

```text
All commands pass. The real Odin list/show commands expose the curated software-work capabilities and curation metadata.
```

## Rollout Notes

- No database migration is planned for this slice.
- No live GitHub mutation is enabled by this slice.
- No arbitrary API execution is enabled by this slice.
- No production deployment behavior changes.
- PR body must include a fenced `odin` command block under `## Commands Run` because the repo PR verifier enforces it for user-visible changes.

## Self-Review Checklist

- [x] Every design requirement maps to at least one task.
- [x] No placeholder language remains.
- [x] File paths are exact.
- [x] Commands are exact and start with `cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design &&`.
- [x] Test names, function names, types, and properties are consistent across tasks.
- [x] Tasks are independently reviewable.
- [x] Each task ends with verification and commit.
- [x] The plan avoids speculative abstractions.
- [x] The plan does not implement code during planning.

## Execution Handoff

Execution mode considered: How should this plan be implemented?

Recommended mode: Subagent-Driven.

Assumed mode: Not started in this turn.

Rationale: The active Goal authorized design/spec/planning, not implementation. The plan is ready for task-by-task execution in a follow-up goal or explicit execution instruction.

Create Goals prompt for a fresh session:

```text
Create Goals

Goal: Implement Curated Capabilities from docs/superpowers/plans/2026-05-18-curated-capabilities.md in /home/orchestrator/odin-os/.worktrees/curated-capabilities-design.

Outcome:
Odin exposes curated software-work capabilities for code.edit, tests.run, pull_request.create, and api.call with curation metadata, dry-run-safe invocation evidence, CLI/HTTP readback, focused tests, and real ./bin/odin proof.

Boundaries:
- Follow the plan at docs/superpowers/plans/2026-05-18-curated-capabilities.md.
- Work only in the files named by the plan unless evidence shows a necessary adjacent change.
- Preserve existing behavior outside capability discovery, metadata, and dry-run-safe curated invocation.
- Do not introduce parallel tool runtimes, arbitrary shell execution, arbitrary HTTP execution, live PR writes, production deployment, or autonomous merge.

Approval gates:
- Approval source: docs/superpowers/specs/2026-05-18-curated-capabilities-design.md and the active Curated Capabilities Goal that produced it.
- Continue through routine plan checkpoints without asking "should I proceed?".
- Stop only for missing context, scope expansion, destructive actions, external cost, or a contradiction with the source of truth.

Execution:
- Make atomic commits that each leave the repo coherent.
- Follow the plan task order unless a dependency requires reordering.
- Run the narrow check after each task.
- Run final verification before PR.

Required proof:
- cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && go test ./internal/core/capabilities ./internal/api/http ./internal/app/lifecycle -count=1
- cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && make build
- cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && ODIN_ROOT="$(mktemp -d)" ./bin/odin capabilities list --curated --json
- cd /home/orchestrator/odin-os/.worktrees/curated-capabilities-design && ODIN_ROOT="$(mktemp -d)" ./bin/odin capabilities show code.edit --json

Delivery:
- Open a PR with Summary, Proven, Unproven, Risks, and Commands Run.
- Include a fenced real odin command block under Commands Run.
- Monitor checks when available.
- Fix failures in follow-up atomic commits.
- Merge only if checks pass and repo policy permits.

Stop condition:
Stop and report evidence if the plan is wrong, required commands cannot run, scope expands, or implementation would contradict the source of truth.
```
