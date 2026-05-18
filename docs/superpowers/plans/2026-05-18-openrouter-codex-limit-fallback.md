# OpenRouter Codex Limit Fallback Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use `superpowers:subagent-driven-development` for task-by-task execution or `superpowers:executing-plans` for inline execution. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Implement a real OpenRouter broker executor and budget-aware route path so Odin can route eligible work away from Codex Pro when weekly limits are low.

**Source of Truth:** `docs/superpowers/specs/2026-05-18-openrouter-codex-limit-fallback-design.md`

**Architecture:** Keep Odin as the runtime authority. Replace the static `openrouter_api` executor with a secret-safe HTTP executor, add budget and usage evidence, then let task requirement mapping and route configuration select the broker lane only for eligible work.

**Tech Stack:** Go, `net/http`, existing `internal/executors/contract`, `internal/executors/router`, `internal/runtime/jobs`, SQLite evidence paths, repo-local `odin` commands.

**Verification Strategy:** TDD at the executor, router, and job-service seams; broad package tests; `make build`; fixture-backed real `./bin/odin` proof with a temporary `ODIN_ROOT`. Live OpenRouter spend is outside this plan unless the operator explicitly approves it later.

**Approval Source:** Active Codex Goal `019e3c1a-a148-7a22-a0d5-a682dab27cbc` and committed design spec `f66dc930`.

---

## Scope

Proceeding with one plan: the OpenRouter Codex-limit fallback execution slice.

This plan does not implement provider-side tool mutation, live OpenRouter spend, ChatGPT/Codex Pro quota scraping, or a new Odin runtime service.

## File Map

- Modify: `internal/executors/openrouter_api/adapter.go`
  - Current responsibility: static broker executor placeholder.
  - Planned change: real OpenRouter executor with health, capabilities, run, estimate, unsupported resume, unsupported cancel, redaction, budget blocking, and HTTP injection for tests.

- Create: `internal/executors/openrouter_api/adapter_test.go`
  - Responsibility: executor request mapping, response parsing, secret redaction, budget blocking, error mapping, health, and cost estimation tests.
  - Used by: `go test ./internal/executors/openrouter_api -count=1`.

- Modify: `internal/executors/contract/types.go`
  - Current responsibility: portable executor contract, task requirements, budget hints, capabilities, and result metadata.
  - Planned change: add only the smallest missing budget or unsupported-operation error shape if the executor cannot express required behavior with existing types.

- Modify: `internal/executors/router/config.go`
  - Current responsibility: load and validate executor config.
  - Planned change: support named route profiles only if the existing refinement model cannot express `codex_limit_fallback` cleanly.

- Modify: `internal/executors/router/router.go`
  - Current responsibility: select the first healthy capability-compatible executor.
  - Planned change: expose route decision metadata needed by run evidence if existing `Decision.Considered` is insufficient.

- Modify: `internal/executors/router/router_test.go`
  - Covers: broker route selection, profile/refinement selection, disabled or unhealthy OpenRouter rejection, and capability rejection reasons.

- Modify: `config/executors.yaml`
  - Current responsibility: authored executor inventory and route policy.
  - Planned change: add or refine a broker-eligible route/profile for `codex_limit_fallback` without changing default routing behavior.

- Modify: `config/models.yaml`
  - Current responsibility: authored model metadata.
  - Planned change: pin a default OpenRouter model id and basic metadata used by tests and estimates.

- Modify: `internal/runtime/jobs/service.go`
  - Current responsibility: create task specs, choose executors, dispatch runs, record evidence.
  - Planned change: derive executor requirements from task intent/profile instead of hard-coding `AllowedClasses: [plan_backed_cli]` for every queued task.

- Modify: `internal/runtime/jobs/service_test.go`
  - Covers: broker-eligible work selects `openrouter_api`; mutation work still requires plan-backed or sandbox-capable execution; selected route/model/budget metadata reaches run evidence.

- Modify: `internal/runtime/health/service.go`
  - Current responsibility: sample configured executor health and report readiness.
  - Planned change: preserve explicit OpenRouter health details while redacting secrets if executor details become richer.

- Modify: `internal/runtime/health/service_test.go`
  - Covers: OpenRouter unavailable without credentials and healthy fixture samples do not leak credential-looking values.

- Modify: `docs/contracts/executor-contract.md`
  - Current responsibility: executor classes and safety rules.
  - Planned change: document OpenRouter broker execution, budget-required dispatch, text-only default, and unsupported resume/cancel.

- Modify: `docs/contracts/executor-routing.md`
  - Current responsibility: route selection contract.
  - Planned change: document `codex_limit_fallback` profile/refinement and evidence expectations.

## Task 1: Implement Secret-Safe OpenRouter Executor Core

**Purpose:** Replace the static `openrouter_api` placeholder with a real, testable executor that can call OpenRouter through injected HTTP clients without spending money in tests.

**Files:**
- Modify: `internal/executors/openrouter_api/adapter.go`
- Create: `internal/executors/openrouter_api/adapter_test.go`

**Acceptance Criteria:**
- [ ] Missing `OPENROUTER_API_KEY` reports unavailable health and does not attempt HTTP.
- [ ] Health can verify a mocked model response and returns healthy without exposing the key.
- [ ] `RunTask` maps a `contract.TaskSpec` to OpenRouter chat completions with a configured model.
- [ ] Successful mocked responses return `contract.ExecutionResult` with safe metadata.
- [ ] 401, 403, 429, 5xx, timeout, invalid JSON, and missing choices map to structured failures.
- [ ] `ResumeTask` and `CancelTask` return explicit unsupported errors.

- [ ] **Step 1: Write the failing tests**

Add `internal/executors/openrouter_api/adapter_test.go` with tests named:

```go
func TestHealthUnavailableWithoutAPIKey(t *testing.T)
func TestHealthChecksConfiguredModelWithoutLeakingKey(t *testing.T)
func TestRunTaskPostsChatCompletionAndReturnsResult(t *testing.T)
func TestRunTaskRequiresBudgetCapBeforeHTTP(t *testing.T)
func TestRunTaskMapsProviderErrors(t *testing.T)
func TestResumeAndCancelAreExplicitlyUnsupported(t *testing.T)
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/executors/openrouter_api -count=1
```

Expected:

```text
FAIL because the tests or real OpenRouter executor behavior do not exist yet.
```

- [ ] **Step 3: Implement the minimal change**

Modify `internal/executors/openrouter_api/adapter.go` to add:

```go
type Option func(*executor)

func WithHTTPClient(client *http.Client) Option
func WithAPIKeyLookup(lookup func() string) Option
func WithBaseURL(baseURL string) Option
func WithModel(model string) Option

func New(options ...Option) contract.Executor
```

Keep default behavior environment-backed:

```go
OPENROUTER_API_KEY
OPENROUTER_BASE_URL
OPENROUTER_MODEL
```

Use `https://openrouter.ai/api/v1` and a repo-selected default model when env values are absent. Do not log or persist the key.

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/executors/openrouter_api -count=1
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/executors/... -count=1
```

Expected:

```text
PASS
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/odin-os && git status --short
cd /home/orchestrator/odin-os && git add internal/executors/openrouter_api/adapter.go internal/executors/openrouter_api/adapter_test.go
cd /home/orchestrator/odin-os && git commit -m "feat: add openrouter executor core"
```

## Task 2: Add Budget And Usage Evidence

**Purpose:** Ensure OpenRouter dispatch cannot spend without explicit caps and records cost/usage metadata for operator readback.

**Files:**
- Modify: `internal/executors/openrouter_api/adapter.go`
- Modify: `internal/executors/openrouter_api/adapter_test.go`
- Modify: `internal/executors/contract/types.go`
- Test: `internal/executors/contract/types_test.go`

**Acceptance Criteria:**
- [ ] `RunTask` refuses paid dispatch when `TaskSpec.Budget.MaxCostUSD <= 0`.
- [ ] `EstimateCost` uses model pricing when configured and returns a non-negative estimate.
- [ ] Response usage fields are converted into safe result metadata.
- [ ] Cost metadata never includes API keys, Authorization headers, raw provider account ids, or raw prompt text.
- [ ] Existing contract tests still pass.

- [ ] **Step 1: Write the failing tests**

Extend `internal/executors/openrouter_api/adapter_test.go` with:

```go
func TestRunTaskRecordsUsageAndBudgetMetadata(t *testing.T)
func TestEstimateCostUsesConfiguredModelPricing(t *testing.T)
func TestResultMetadataRedactsSensitiveProviderFields(t *testing.T)
```

Only modify `internal/executors/contract/types_test.go` if a new contract helper or error type is required.

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/executors/openrouter_api ./internal/executors/contract -count=1
```

Expected:

```text
FAIL because budget and usage evidence are not fully implemented.
```

- [ ] **Step 3: Implement the minimal change**

Modify the OpenRouter executor to emit result metadata keys:

```text
executor_lane
executor_class
openrouter_model
usage_prompt_tokens
usage_completion_tokens
usage_total_tokens
usage_cost_credits
usage_cost_usd
budget_max_cost_usd
```

Add a small redaction helper local to `internal/executors/openrouter_api` unless an existing repo-wide helper is already available.

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/executors/openrouter_api ./internal/executors/contract -count=1
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/executors/... -count=1
```

Expected:

```text
PASS
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/odin-os && git status --short
cd /home/orchestrator/odin-os && git add internal/executors/openrouter_api/adapter.go internal/executors/openrouter_api/adapter_test.go internal/executors/contract/types.go internal/executors/contract/types_test.go
cd /home/orchestrator/odin-os && git commit -m "feat: require budgets for openrouter execution"
```

## Task 3: Add Codex-Limit Routing Profile

**Purpose:** Make OpenRouter selectable by policy for eligible work without changing default routing behavior.

**Files:**
- Modify: `config/executors.yaml`
- Modify: `config/models.yaml`
- Modify: `internal/executors/router/config.go`
- Modify: `internal/executors/router/router.go`
- Modify: `internal/executors/router/router_test.go`
- Modify: `internal/executors/router/promotion_overlay_test.go`

**Acceptance Criteria:**
- [ ] Default routing remains backward-compatible.
- [ ] `codex_limit_fallback` can prefer `openrouter_api` for broker-eligible task kinds.
- [ ] Router decisions preserve considered executor reasons.
- [ ] Disabled, unhealthy, or capability-incompatible OpenRouter is rejected with a visible reason.
- [ ] Config validation still rejects executors outside the bootstrap catalog.

- [ ] **Step 1: Write the failing tests**

Add or update router tests:

```go
func TestCodexLimitFallbackProfilePrefersOpenRouterForBrokerEligibleWork(t *testing.T)
func TestDefaultRouteStillPrefersCodexHeadless(t *testing.T)
func TestOpenRouterProfileRejectsIncompatibleTaskRequirements(t *testing.T)
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/executors/router -count=1
```

Expected:

```text
FAIL because the route/profile behavior is not implemented or configured.
```

- [ ] **Step 3: Implement the minimal change**

Prefer using the existing routing refinement model. Add new config fields only if the refinement model cannot represent the profile without ambiguity.

Update `config/models.yaml` with a concrete OpenRouter default model id and pricing metadata needed by tests. Keep model names easy to change through config.

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/executors/router -count=1
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/executors/... -count=1
```

Expected:

```text
PASS
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/odin-os && git status --short
cd /home/orchestrator/odin-os && git add config/executors.yaml config/models.yaml internal/executors/router/config.go internal/executors/router/router.go internal/executors/router/router_test.go internal/executors/router/promotion_overlay_test.go
cd /home/orchestrator/odin-os && git commit -m "feat: add codex limit routing profile"
```

## Task 4: Derive Job Executor Requirements From Work Intent

**Purpose:** Stop standard work dispatch from hard-coding plan-backed CLI requirements for every task, while preserving mutation safety.

**Files:**
- Modify: `internal/runtime/jobs/service.go`
- Modify: `internal/runtime/jobs/service_test.go`

**Acceptance Criteria:**
- [ ] Text-only planning, research, review, QA, summarization, and classification work can allow `broker_executor`.
- [ ] Mutation/build work still requires plan-backed, sandboxed, or otherwise local execution authority.
- [ ] Broker-eligible tasks include a positive `MaxCostUSD` before dispatch.
- [ ] Existing Codex-backed dispatch tests still pass.
- [ ] OpenRouter route/model/budget metadata reaches execution evidence.

- [ ] **Step 1: Write the failing tests**

Add tests to `internal/runtime/jobs/service_test.go`:

```go
func TestDispatchBrokerEligibleWorkSelectsOpenRouterUnderCodexLimitProfile(t *testing.T)
func TestDispatchMutationWorkDoesNotSelectBrokerExecutor(t *testing.T)
func TestOpenRouterDispatchRequiresPositiveBudget(t *testing.T)
func TestOpenRouterExecutionEvidenceIncludesRouteModelAndBudget(t *testing.T)
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/jobs -run 'TestDispatchBrokerEligibleWorkSelectsOpenRouterUnderCodexLimitProfile|TestDispatchMutationWorkDoesNotSelectBrokerExecutor|TestOpenRouterDispatchRequiresPositiveBudget|TestOpenRouterExecutionEvidenceIncludesRouteModelAndBudget' -count=1
```

Expected:

```text
FAIL because job specs always require plan-backed CLI behavior or do not propagate OpenRouter evidence.
```

- [ ] **Step 3: Implement the minimal change**

Add a focused helper in `internal/runtime/jobs/service.go`:

```go
func requirementsForTask(task sqlite.Task, request ExecutionRequest, profile string) contract.Requirements
```

Use existing task intent, action key, delivery profile, request metadata, or route profile state. Do not infer mutation safety from title text.

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/jobs -run 'TestDispatchBrokerEligibleWorkSelectsOpenRouterUnderCodexLimitProfile|TestDispatchMutationWorkDoesNotSelectBrokerExecutor|TestOpenRouterDispatchRequiresPositiveBudget|TestOpenRouterExecutionEvidenceIncludesRouteModelAndBudget' -count=1
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/jobs ./internal/executors/router ./internal/executors/openrouter_api -count=1
```

Expected:

```text
PASS
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/odin-os && git status --short
cd /home/orchestrator/odin-os && git add internal/runtime/jobs/service.go internal/runtime/jobs/service_test.go
cd /home/orchestrator/odin-os && git commit -m "feat: route broker eligible work to openrouter"
```

## Task 5: Expose Health And Operator Contracts

**Purpose:** Make the fallback lane visible and documented through existing Odin health and routing contracts.

**Files:**
- Modify: `internal/runtime/health/service.go`
- Modify: `internal/runtime/health/service_test.go`
- Modify: `docs/contracts/executor-contract.md`
- Modify: `docs/contracts/executor-routing.md`

**Acceptance Criteria:**
- [ ] Health samples distinguish missing OpenRouter credentials from provider/model failures.
- [ ] Health details never leak credential-looking values.
- [ ] Executor contract documents OpenRouter budget-required broker execution.
- [ ] Routing contract documents the low-Codex-limit profile and default-route compatibility.

- [ ] **Step 1: Write the failing tests**

Add or update tests in `internal/runtime/health/service_test.go`:

```go
func TestExecutorHealthRedactsOpenRouterCredentialDetails(t *testing.T)
func TestDoctorReportsOpenRouterUnavailableWithoutCredentials(t *testing.T)
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/health -run 'TestExecutorHealthRedactsOpenRouterCredentialDetails|TestDoctorReportsOpenRouterUnavailableWithoutCredentials' -count=1
```

Expected:

```text
FAIL because OpenRouter-specific health details are not yet represented or redacted.
```

- [ ] **Step 3: Implement the minimal change**

Keep health changes generic where possible. If redaction belongs in the OpenRouter executor result details, keep `internal/runtime/health/service.go` unchanged and document that in the commit message.

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/health -run 'TestExecutorHealthRedactsOpenRouterCredentialDetails|TestDoctorReportsOpenRouterUnavailableWithoutCredentials' -count=1
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/runtime/health ./internal/app/lifecycle -count=1
```

Expected:

```text
PASS
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/odin-os && git status --short
cd /home/orchestrator/odin-os && git add internal/runtime/health/service.go internal/runtime/health/service_test.go docs/contracts/executor-contract.md docs/contracts/executor-routing.md
cd /home/orchestrator/odin-os && git commit -m "docs: define openrouter fallback operator contract"
```

## Task 6: Prove The Fallback Through Real Odin Commands

**Purpose:** Validate the implementation through repo-owned commands without live OpenRouter spend.

**Files:**
- Modify: `internal/app/lifecycle/run_test.go`
- Modify: `internal/app/lifecycle/serve_test.go`
- Modify: `docs/superpowers/plans/2026-05-18-openrouter-codex-limit-fallback.md`

**Acceptance Criteria:**
- [ ] `make build` succeeds.
- [ ] `./bin/odin help` shows the real command surface.
- [ ] Temporary `ODIN_ROOT` proof shows OpenRouter unavailable without credentials.
- [ ] Fixture-backed proof shows broker-eligible work dispatches to `openrouter_api` under the fallback profile.
- [ ] `odin work dispatch`, `odin work execute`, `odin healthcheck`, and `odin runs show` prove operator-visible state.
- [ ] No live OpenRouter API spend occurs.

- [ ] **Step 1: Write the failing tests**

Add lifecycle-level tests only for command integration gaps not already covered by package tests:

```go
func TestOdinWorkDispatchUsesOpenRouterFallbackProfile(t *testing.T)
func TestOdinDoctorShowsOpenRouterCredentialBoundary(t *testing.T)
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/app/lifecycle -run 'TestOdinWorkDispatchUsesOpenRouterFallbackProfile|TestOdinDoctorShowsOpenRouterCredentialBoundary' -count=1
```

Expected:

```text
FAIL because command-level fallback proof is not wired or fixture configuration is missing.
```

- [ ] **Step 3: Implement the minimal change**

Use existing lifecycle test helpers and fixture executors. Avoid adding a live API dependency. Update this plan's proof notes if the actual command sequence changes during implementation.

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/app/lifecycle -run 'TestOdinWorkDispatchUsesOpenRouterFallbackProfile|TestOdinDoctorShowsOpenRouterCredentialBoundary' -count=1
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/app/lifecycle ./internal/runtime/jobs ./internal/executors/... -count=1
cd /home/orchestrator/odin-os && make build
```

Expected:

```text
PASS
```

- [ ] **Step 6: Run real Odin proof**

Run:

```bash
cd /home/orchestrator/odin-os && ./bin/odin help
cd /home/orchestrator/odin-os && ODIN_ROOT="$(mktemp -d)" ./bin/odin doctor --json
cd /home/orchestrator/odin-os && ODIN_ROOT="$(mktemp -d)" ./bin/odin healthcheck --json
```

Expected:

```text
The command surface renders, doctor/healthcheck complete, and OpenRouter readiness is explicit without credentials. No live OpenRouter request is made.
```

- [ ] **Step 7: Commit**

```bash
cd /home/orchestrator/odin-os && git status --short
cd /home/orchestrator/odin-os && git add internal/app/lifecycle/run_test.go internal/app/lifecycle/serve_test.go docs/superpowers/plans/2026-05-18-openrouter-codex-limit-fallback.md
cd /home/orchestrator/odin-os && git commit -m "test: prove openrouter fallback through odin commands"
```

## Final Verification

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/executors/openrouter_api ./internal/executors/router ./internal/runtime/jobs ./internal/runtime/health ./internal/app/lifecycle -count=1
cd /home/orchestrator/odin-os && make build
cd /home/orchestrator/odin-os && ./bin/odin help
cd /home/orchestrator/odin-os && ODIN_ROOT="$(mktemp -d)" ./bin/odin doctor --json
cd /home/orchestrator/odin-os && ODIN_ROOT="$(mktemp -d)" ./bin/odin healthcheck --json
```

Expected:

```text
All commands pass. OpenRouter is unavailable without credentials, fixture-backed OpenRouter tests pass, route decisions are visible, and no live API spend occurs.
```

Optional full check before PR:

```bash
cd /home/orchestrator/odin-os && make ci
```

Expected:

```text
PASS
```

## Rollout Notes

- Environment: configure `OPENROUTER_API_KEY` only in the Odin runtime env when live use is approved.
- Budget: live use requires a positive per-task or profile budget cap and a workspace/day or workspace/week cap.
- Default behavior: Codex remains the default plan-backed lane unless the fallback profile or approved routing refinement is active.
- Live spend: first live OpenRouter proof requires explicit operator approval and a low dollar cap.
- Rollback: disable the fallback profile or set `openrouter_api.enabled=false` in `config/executors.yaml`; no migration rollback is expected for the first slice.

## Self-Review Checklist

- [x] Every design requirement maps to at least one task.
- [x] No placeholder language remains.
- [x] File paths are exact.
- [x] Commands are exact and start with `cd /home/orchestrator/odin-os &&`.
- [x] Test names, function names, types, and properties are consistent across tasks.
- [x] Tasks are independently reviewable.
- [x] Each task ends with verification and commit.
- [x] The plan avoids speculative abstractions.
- [x] The plan does not start implementation.

## Execution Handoff

Plan execution should use task-by-task development. Subagent-driven execution is appropriate once the user selects implementation because the tasks are independently reviewable and mostly have disjoint primary files, but this planning goal does not authorize starting implementation in this turn.
