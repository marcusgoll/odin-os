# Clean Executor Replacement Design

Date: 2026-05-20
Status: Approved

## Goal

Replace the disabled executors (`codex_headless`, `claude_code_headless`, `anthropic_api`) with a clean, coherent routing topology centered on `kimi_cli_headless` and `openrouter_api`. Fix the integration test suite broken by the symlinked `odin-os-live` workspace root. Return the codebase to a healthy state where all tests pass and the runtime reports ready.

## Problem Summary

1. **WIP leaves executors disabled without completing route replacement.** The working tree disables `codex_headless`, `claude_code_headless`, and `anthropic_api`, but elevated build routes still reference `codex_headless` with empty fallbacks. The `default` and `research` routes were moved to `openrouter_api`, yet `kimi_cli_headless` was added but left `enabled: false`. Result: 15 unit test packages fail with `no executor satisfied route requirements`.
2. **Integration tests fail due to symlinked repo root.** `odin-os-live` is a symlink to `/home/orchestrator/.local/share/odin-os/releases/...`. `filepath.WalkDir` does not follow symlinks, so `copyPortableRepoTree` in the integration test helper copies nothing, causing `config/projects.yaml: no such file or directory` errors across the entire integration suite.
3. **Runtime health is degraded.** `./bin/odin doctor` reports `status=degraded`; `healthcheck` reports `not ready: executor health sampling failed` because the enabled executors cannot satisfy the configured routes.\n
## Executor Hierarchy

### Active executors

| Executor | Class | Role |
|----------|-------|------|
| `kimi_cli_headless` | `plan_backed_cli` | Primary plan-backed CLI. Replaces `codex_headless` and `claude_code_headless`. |
| `openrouter_api` | `broker_executor` | Primary broker/API. Already promoted in WIP; replaces `anthropic_api`. |
| `gemini_cli_headless` | `plan_backed_cli` | Universal fallback plan-backed CLI. |
| `openai_api` | `api_executor` | Deep API fallback. |
| `google_api` | `api_executor` | Deep API fallback. |
| `xai_api` | `api_executor` | Deep API fallback. |

### Disabled executors

| Executor | Reason |
|----------|--------|
| `codex_headless` | Intentionally replaced by `kimi_cli_headless`. |
| `claude_code_headless` | Intentionally replaced by `kimi_cli_headless`. |
| `anthropic_api` | Intentionally replaced by `openrouter_api`. |

## Route Topology

| Route | Preferred | Fallback |
|-------|-----------|----------|
| low-risk-frontend-build | openrouter_api | kimi_cli_headless, gemini_cli_headless |
| elevated-frontend-build | kimi_cli_headless | gemini_cli_headless |
| low-risk-backend-build | openrouter_api | kimi_cli_headless, gemini_cli_headless |
| elevated-backend-build | kimi_cli_headless | gemini_cli_headless |
| cheap-grunt | openrouter_api | gemini_cli_headless, openai_api |
| default | kimi_cli_headless, openrouter_api | gemini_cli_headless, openai_api, google_api, xai_api |
| research | kimi_cli_headless, openrouter_api | gemini_cli_headless, openai_api, google_api |

### Rationale

- **Elevated work** (medium/high risk) prefers `plan_backed_cli` for judgment and sandboxing.
- **Low-risk work** prefers the broker (`openrouter_api`) for cost and latency.
- **Default and research** give `kimi_cli_headless` first shot, then `openrouter_api`, then the fallback chain.
- **Gemini CLI** remains the reliable universal fallback across all routes.

## Config Changes

### `config/executors.yaml`

1. Change `kimi_cli_headless.enabled` from `false` to `true`.
2. Update route definitions per the Route Topology table above.
3. Keep `codex_headless`, `claude_code_headless`, and `anthropic_api` as `enabled: false`.

### `config/models.yaml`

Keep the existing WIP additions:
- `kimi-cli-latest` model profile (provider: moonshot, adapter: kimi_cli_headless, capabilities include judgment, code, frontend, backend, review, planning, tools).
- Updated `openrouter-kimi-k2-6` with expanded capabilities and token limits.
- Updated `openrouter-cheap-general` provider model ID.

## Code Changes

### Already correct (WIP already done)

- `internal/executors/kimi_cli/adapter.go` — uses `harness.NewDriver("kimi_cli_headless", "ODIN_KIMI_DRIVER", "kimi")`, which supports all standard plan-backed CLI task kinds and scopes.
- `internal/executors/router/catalog.go` — already imports and registers `kimi_cli.NewHeadless()`.
- `internal/executors/openrouter_api/adapter.go` — WIP added live-transport support via `OPENROUTER_API_ENDPOINT` and `OPENROUTER_API_KEY` env vars. Keep these changes.

### Required fix

- `tests/integration/helpers_test.go` — `sourceProjectRoot` must resolve symlinks before returning the project root. Use `filepath.EvalSymlinks` on the computed path so that `copyPortableRepoTree` receives the real directory path instead of the `odin-os-live` symlink.

## Test Fix Strategy

### Category A — Integration tests (symlink root cause)

Fix `sourceProjectRoot` in `tests/integration/helpers_test.go`. After this change, all integration tests that previously failed with `config/projects.yaml: no such file or directory` should pass because `copyPortableRepoTree` will traverse the actual directory tree.

### Category B — Unit tests with hard-coded `codex_headless` mocks

These tests provide a mock executor map that only includes `codex_headless`. Since the new routes no longer reference `codex_headless`, the router cannot find a matching executor.

| Package | Fix |
|---------|-----|
| `internal/core/execution` | Update `testExecutionExecutors()` to mock `kimi_cli_headless` instead of `codex_headless`. Match class (`plan_backed_cli`), health (`Healthy`), and capabilities (supports headless plan, all standard task kinds and scopes). |
| `internal/executors/router` | Update `TestConfiguredPolicyRoutesOnlyLowRiskFrontendBuildToOpenRouter` and `TestRepoConfigResearchRouteUsesHarnessBackedLanesOnly` to assert against the new preferred executors (`kimi_cli_headless` for elevated, `openrouter_api` or `kimi_cli_headless` for research). |
| `internal/runtime/conversation` | Update `TestServiceRespondUsesExecutorBackedFallback` mock and expected route to match the new topology. |

### Category C — Unit tests using `DefaultCatalog()` or runtime delegation

| Package | Fix |
|---------|-----|
| `internal/runtime/delegations` | 8 tests fail because child work items route through the default catalog. The catalog already includes `kimi_cli_headless`; failures are caused by route/config misalignment. Once config routes reference enabled executors, these should resolve. Verify and update any assertions that check for specific executor keys in output. |
| `internal/runtime/factory` | 4 tests fail because factory lane tasks route through governance. The `default` route now prefers `kimi_cli_headless`; with the catalog and config aligned, routing will succeed. Update any assertions that hard-code expected executor keys or error strings. |

## Validation Criteria

- [ ] `go test ./internal/...` passes with zero failures.
- [ ] `go test ./tests/integration` passes with zero failures.
- [ ] `./bin/odin healthcheck` reports `runtime ready`.
- [ ] `./bin/odin doctor` reports status better than `degraded`.
- [ ] Working tree is clean and committed to a branch.

## Risks

- **Test assertion brittleness:** Some tests may assert on specific executor keys in output strings or metadata. These will need individual attention.
- **Integration test environment dependency:** A minority of integration tests require external services (Chrome CDP, live APIs). The symlink fix resolves the setup-time failure, but runtime dependencies remain. The acceptance is that the `createPortableProjectRoot` failure is eliminated.
- **Model capability parity:** `kimi-cli-latest` claims broad capabilities. If any task class was uniquely supported by `codex-latest` or `claude-code-latest` and is missing from the Kimi profile, routing will fail at the capability-matching stage. The model profile must be verified against the task classes required by each route.
