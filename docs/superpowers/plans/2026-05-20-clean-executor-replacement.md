# Clean Executor Replacement Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use `superpowers:subagent-driven-development` for task-by-task execution or `superpowers:executing-plans` for inline execution. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace disabled executors with a clean routing topology centered on `kimi_cli_headless` and `openrouter_api`, fix the symlinked repo root breaking integration tests, and return all tests and runtime health to green.

**Source of Truth:** `docs/superpowers/specs/2026-05-20-clean-executor-replacement-design.md`

**Architecture:** Update `config/executors.yaml` to enable `kimi_cli_headless` and replace disabled executor references in routes. Fix `tests/integration/helpers_test.go` to resolve the `odin-os-live` symlink before copying. Update unit test mocks and assertions to align with the new route topology. No new adapters or services needed.

**Tech Stack:** Go, YAML config, standard library (`path/filepath`).

**Verification Strategy:** `go test ./internal/...` and `go test ./tests/integration` must pass. `./bin/odin healthcheck` must report ready.

**Approval Source:** User-approved design ("yes" to Approach 2).

---

## File Map

- Modify: `config/executors.yaml`
  - Current responsibility: Defines enabled executors and routing policy.
  - Planned change: Enable `kimi_cli_headless`; update routes to replace disabled executor references.

- Modify: `tests/integration/helpers_test.go`
  - Current responsibility: Sets up portable repo root for integration tests.
  - Planned change: Resolve symlinks in `sourceProjectRoot` so `copyPortableRepoTree` traverses the real directory.

- Modify: `internal/core/execution/service_test.go`
  - Current responsibility: Tests execution service with mock executors.
  - Planned change: Replace `codex_headless` mock with `kimi_cli_headless` mock in `testExecutionExecutors()`.

- Modify: `internal/executors/router/router_test.go`
  - Current responsibility: Tests route selection and policy enforcement.
  - Planned change: Update assertions that expect specific preferred executors on elevated and research routes.

- Modify: `internal/runtime/conversation/service_test.go`
  - Current responsibility: Tests conversation service fallback behavior.
  - Planned change: Update mock executor and expected fallback to match new route topology.

- Modify: `internal/runtime/delegations/*_test.go`
  - Current responsibility: Tests portal delivery and child delegation routing.
  - Planned change: Update any assertions that check for specific executor keys in task output or metadata.

- Modify: `internal/runtime/factory/*_test.go`
  - Current responsibility: Tests factory lane task admission and execution.
  - Planned change: Update assertions that hard-code expected executor keys or error strings.

---

### Task 1: Fix integration test symlink root cause

**Purpose:** Eliminate the `config/projects.yaml: no such file or directory` failure that affects the entire integration suite.

**Files:**
- Modify: `tests/integration/helpers_test.go`

**Acceptance Criteria:**
- [ ] `TestAlphaAcceptance` passes.
- [ ] `filepath.WalkDir` in `copyPortableRepoTree` traverses the full repo tree.

- [ ] **Step 1: Confirm the failure**

Run:

```bash
cd /home/orchestrator/odin-os-live && go test -v -run TestAlphaAcceptance ./tests/integration
```

Expected:

```text
--- FAIL: TestAlphaAcceptance (0.00s)
    alpha_acceptance_test.go:124: createPortableProjectRoot() error = open /tmp/odin-os-integration-repo-.../config/projects.yaml: no such file or directory
```

- [ ] **Step 2: Implement the minimal change**

Modify `tests/integration/helpers_test.go` in `sourceProjectRoot`:

```go
func sourceProjectRoot(t *testing.T) string {
	t.Helper()

	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller() failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatalf("resolve project root symlink: %v", err)
	}
	return resolved
}
```

- [ ] **Step 3: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os-live && go test -v -run TestAlphaAcceptance ./tests/integration
```

Expected:

```text
--- PASS: TestAlphaAcceptance (0.00s)
PASS
```

- [ ] **Step 4: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os-live && go test -count=1 ./tests/integration
```

Expected: All integration tests that were failing with `createPortableProjectRoot` errors now pass. Any remaining failures are due to external service dependencies, not setup.

- [ ] **Step 5: Commit**

```bash
cd /home/orchestrator/odin-os-live && git status --short
cd /home/orchestrator/odin-os-live && git add tests/integration/helpers_test.go
cd /home/orchestrator/odin-os-live && git commit -m "fix(integration): resolve symlinked repo root before copying test fixture"
```

---

### Task 2: Update executor config and routes

**Purpose:** Enable `kimi_cli_headless` and establish the clean routing topology that replaces disabled executors.

**Files:**
- Modify: `config/executors.yaml`

**Acceptance Criteria:**
- [ ] `kimi_cli_headless` is `enabled: true`.
- [ ] Elevated build routes prefer `kimi_cli_headless` with `gemini_cli_headless` fallback.
- [ ] Default and research routes prefer `kimi_cli_headless, openrouter_api`.
- [ ] No route references a disabled executor as its only option with empty fallback.

- [ ] **Step 1: Confirm router tests fail due to misaligned config**

Run:

```bash
cd /home/orchestrator/odin-os-live && go test -v -run TestConfiguredPolicyRoutesOnlyLowRiskFrontendBuildToOpenRouter ./internal/executors/router
```

Expected:

```text
--- FAIL: TestConfiguredPolicyRoutesOnlyLowRiskFrontendBuildToOpenRouter (0.00s)
    router_test.go:409: Select(elevated frontend) error = no executor satisfied route requirements for route "elevated-frontend-build"
```

- [ ] **Step 2: Implement the minimal change**

Modify `config/executors.yaml`:

1. Change `kimi_cli_headless.enabled` from `false` to `true`.
2. Update routes:
   - `low-risk-frontend-build`: fallback `[gemini_cli_headless]` → `[kimi_cli_headless, gemini_cli_headless]`
   - `elevated-frontend-build`: preferred `[codex_headless]` → `[kimi_cli_headless]`; fallback `[]` → `[gemini_cli_headless]`
   - `low-risk-backend-build`: fallback `[gemini_cli_headless]` → `[kimi_cli_headless, gemini_cli_headless]`
   - `elevated-backend-build`: preferred `[codex_headless]` → `[kimi_cli_headless]`; fallback `[]` → `[gemini_cli_headless]`
   - `default`: preferred `[openrouter_api]` → `[kimi_cli_headless, openrouter_api]`; fallback `[gemini_cli_headless, openai_api, google_api, xai_api]`
   - `research`: preferred `[openrouter_api]` → `[kimi_cli_headless, openrouter_api]`; fallback `[gemini_cli_headless, openai_api, google_api]`

- [ ] **Step 3: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os-live && go test -v -run TestConfiguredPolicyRoutesOnlyLowRiskFrontendBuildToOpenRouter ./internal/executors/router
```

Expected:

```text
PASS
```

- [ ] **Step 4: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os-live && go test -count=1 ./internal/executors/router
```

Expected: Pass (may still fail if test assertions expect old executor keys; those are fixed in Task 4).

- [ ] **Step 5: Commit**

```bash
cd /home/orchestrator/odin-os-live && git status --short
cd /home/orchestrator/odin-os-live && git add config/executors.yaml
cd /home/orchestrator/odin-os-live && git commit -m "feat(config): enable kimi_cli_headless and replace disabled executor routes"
```

---

### Task 3: Fix core/execution unit test mocks

**Purpose:** The execution service tests mock `codex_headless`, but the `default` route now prefers `kimi_cli_headless`. The mock must match the new preferred executor.

**Files:**
- Modify: `internal/core/execution/service_test.go`

**Acceptance Criteria:**
- [ ] `testExecutionExecutors()` provides a `kimi_cli_headless` mock with `plan_backed_cli` class, `HealthStatusHealthy`, and `SupportsHeadlessPlan: true`.
- [ ] `TestExecuteNextQueuedCompletesCutoverProjectTask` passes.
- [ ] `TestExecuteNextQueuedPreservesBlockedTaskWhenApprovalGateTripsBeforeStart` passes.

- [ ] **Step 1: Confirm the failures**

Run:

```bash
cd /home/orchestrator/odin-os-live && go test -v -run "TestExecuteNextQueuedCompletesCutoverProjectTask|TestExecuteNextQueuedPreservesBlockedTaskWhenApprovalGateTripsBeforeStart" ./internal/core/execution
```

Expected:

```text
--- FAIL: TestExecuteNextQueuedCompletesCutoverProjectTask (0.23s)
    service_test.go:53: ExecuteNextQueued() error = no executor satisfied route requirements for route "default"
--- FAIL: TestExecuteNextQueuedPreservesBlockedTaskWhenApprovalGateTripsBeforeStart (0.23s)
    ...
```

- [ ] **Step 2: Implement the minimal change**

Modify `internal/core/execution/service_test.go` in `testExecutionExecutors()`:

Replace:

```go
"codex_headless": executionTestExecutor{
    key: "codex_headless",
    ...
}
```

With:

```go
"kimi_cli_headless": executionTestExecutor{
    key: "kimi_cli_headless",
    result: contract.ExecutionResult{
        Status: "completed",
        Output: "task complete",
    },
}
```

Ensure `executionTestExecutor.Class()` returns `contract.ExecutorClassPlanBackedCLI` and `Capabilities()` returns `SupportsHeadlessPlan: true` with all standard task kinds and scopes (already true for the mock).

- [ ] **Step 3: Run the narrow tests and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os-live && go test -v -run "TestExecuteNextQueuedCompletesCutoverProjectTask|TestExecuteNextQueuedPreservesBlockedTaskWhenApprovalGateTripsBeforeStart" ./internal/core/execution
```

Expected:

```text
PASS
```

- [ ] **Step 4: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os-live && go test -count=1 ./internal/core/execution
```

Expected: All tests in package pass.

- [ ] **Step 5: Commit**

```bash
cd /home/orchestrator/odin-os-live && git status --short
cd /home/orchestrator/odin-os-live && git add internal/core/execution/service_test.go
cd /home/orchestrator/odin-os-live && git commit -m "test(execution): align mocks with kimi_cli_headless as preferred executor"
```

---

### Task 4: Fix router unit test assertions

**Purpose:** Router tests assert specific preferred executors for elevated and research routes. Update them to expect `kimi_cli_headless`.

**Files:**
- Modify: `internal/executors/router/router_test.go`

**Acceptance Criteria:**
- [ ] `TestConfiguredPolicyRoutesOnlyLowRiskFrontendBuildToOpenRouter` expects `kimi_cli_headless` on elevated-frontend-build.
- [ ] `TestRepoConfigResearchRouteUsesHarnessBackedLanesOnly` expects `kimi_cli_headless` or `openrouter_api` on research route.

- [ ] **Step 1: Confirm the failures**

Run:

```bash
cd /home/orchestrator/odin-os-live && go test -v -run "TestConfiguredPolicyRoutesOnlyLowRiskFrontendBuildToOpenRouter|TestRepoConfigResearchRouteUsesHarnessBackedLanesOnly" ./internal/executors/router
```

Expected:

```text
--- FAIL: TestConfiguredPolicyRoutesOnlyLowRiskFrontendBuildToOpenRouter (0.00s)
    router_test.go:409: Select(elevated frontend) error = no executor satisfied route requirements for route "elevated-frontend-build"
--- FAIL: TestRepoConfigResearchRouteUsesHarnessBackedLanesOnly (0.00s)
    ...
```

- [ ] **Step 2: Implement the minimal changes**

In `internal/executors/router/router_test.go`:

1. For `TestConfiguredPolicyRoutesOnlyLowRiskFrontendBuildToOpenRouter`: update the test setup to include a mock `kimi_cli_headless` executor (if not already present) and assert that the elevated-frontend-build decision uses `kimi_cli_headless`.
2. For `TestRepoConfigResearchRouteUsesHarnessBackedLanesOnly`: update the assertion to expect `kimi_cli_headless` or `openrouter_api` as the research route preferred executor.

Exact line numbers and assertions depend on the current test file; use patch-shaped changes around the failing assertions.

- [ ] **Step 3: Run the narrow tests and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os-live && go test -v -run "TestConfiguredPolicyRoutesOnlyLowRiskFrontendBuildToOpenRouter|TestRepoConfigResearchRouteUsesHarnessBackedLanesOnly" ./internal/executors/router
```

Expected:

```text
PASS
```

- [ ] **Step 4: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os-live && go test -count=1 ./internal/executors/router
```

Expected: All tests in package pass.

- [ ] **Step 5: Commit**

```bash
cd /home/orchestrator/odin-os-live && git status --short
cd /home/orchestrator/odin-os-live && git add internal/executors/router/router_test.go
cd /home/orchestrator/odin-os-live && git commit -m "test(router): align policy assertions with kimi_cli_headless routing"
```

---

### Task 5: Fix runtime/conversation fallback test

**Purpose:** The conversation service test expects a specific executor-backed fallback. Update it to match the new route topology.

**Files:**
- Modify: `internal/runtime/conversation/service_test.go`

**Acceptance Criteria:**
- [ ] `TestServiceRespondUsesExecutorBackedFallback` passes.

- [ ] **Step 1: Confirm the failure**

Run:

```bash
cd /home/orchestrator/odin-os-live && go test -v -run TestServiceRespondUsesExecutorBackedFallback ./internal/runtime/conversation
```

Expected:

```text
--- FAIL: TestServiceRespondUsesExecutorBackedFallback (0.55s)
    ...
```

- [ ] **Step 2: Implement the minimal change**

Modify `internal/runtime/conversation/service_test.go`:

Update the mock executor map and/or the assertion to reference `kimi_cli_headless` (or `openrouter_api`) instead of `codex_headless`, matching the new `default` route preferred list.

- [ ] **Step 3: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os-live && go test -v -run TestServiceRespondUsesExecutorBackedFallback ./internal/runtime/conversation
```

Expected:

```text
PASS
```

- [ ] **Step 4: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os-live && go test -count=1 ./internal/runtime/conversation
```

Expected: All tests in package pass.

- [ ] **Step 5: Commit**

```bash
cd /home/orchestrator/odin-os-live && git status --short
cd /home/orchestrator/odin-os-live && git add internal/runtime/conversation/service_test.go
cd /home/orchestrator/odin-os-live && git commit -m "test(conversation): align fallback test with new executor routing"
```

---

### Task 6: Fix runtime/delegations and runtime/factory tests

**Purpose:** Delegation and factory tests create tasks that route through the default catalog. Some assertions check for specific executor keys or expect failures that no longer occur once config is aligned.

**Files:**
- Modify: `internal/runtime/delegations/*_test.go`
- Modify: `internal/runtime/factory/*_test.go`

**Acceptance Criteria:**
- [ ] All 8 failing delegations tests pass.
- [ ] All 4 failing factory tests pass.

- [ ] **Step 1: Confirm the failures**

Run:

```bash
cd /home/orchestrator/odin-os-live && go test -count=1 ./internal/runtime/delegations ./internal/runtime/factory
```

Expected: 8 failures in delegations, 4 in factory.

- [ ] **Step 2: Implement the minimal changes**

For each failing test:

1. If the test hard-codes `codex_headless` in an assertion, replace with `kimi_cli_headless`.
2. If the test expects `no executor satisfied route requirements`, verify that the failure reason has changed to a different root cause after config alignment. If the route now resolves, update the test to expect successful routing and adjust downstream assertions accordingly.
3. If the test uses a custom executor catalog, ensure it includes `kimi_cli_headless` with `plan_backed_cli` class and `SupportsHeadlessPlan: true`.

Work file by file, running the narrow test after each change.

- [ ] **Step 3: Run the narrow tests and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os-live && go test -count=1 ./internal/runtime/delegations ./internal/runtime/factory
```

Expected:

```text
ok  	odin-os/internal/runtime/delegations	0.426s
ok  	odin-os/internal/runtime/factory	1.290s
```

- [ ] **Step 4: Commit**

```bash
cd /home/orchestrator/odin-os-live && git status --short
cd /home/orchestrator/odin-os-live && git add internal/runtime/delegations/ internal/runtime/factory/
cd /home/orchestrator/odin-os-live && git commit -m "test(delegations,factory): align delegation and factory tests with kimi routing"
```

---

## Final Verification

Run:

```bash
cd /home/orchestrator/odin-os-live && go test -count=1 ./internal/...
cd /home/orchestrator/odin-os-live && go test -count=1 ./tests/integration
cd /home/orchestrator/odin-os-live && make build
cd /home/orchestrator/odin-os-live && ./bin/odin healthcheck
```

Expected:

```text
ok      (all internal packages)
ok      (integration suite)
runtime ready
```

If any integration test still fails due to an external service dependency (Chrome CDP, live API), verify the failure is not `createPortableProjectRoot` and document it.

## Rollout Notes

- No database migrations.
- No feature flags.
- No external service config changes required (OpenRouter live transport is already opt-in via env vars).
- The `ODIN_KIMI_DRIVER` environment variable must be set to the `kimi` CLI path for `kimi_cli_headless` to report healthy in production. This is standard for all harness-backed executors.
