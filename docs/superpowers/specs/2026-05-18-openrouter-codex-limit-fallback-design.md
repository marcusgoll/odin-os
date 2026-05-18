# OpenRouter Codex Limit Fallback Design

Date: 2026-05-18
Status: approved design under Goal 019e3c1a-a148-7a22-a0d5-a682dab27cbc
Repo: odin-os

## Summary

Odin should be able to keep running governed work when Codex Pro weekly limits are low by routing eligible work to OpenRouter through the existing executor contract. This is a broker fallback lane, not a second Odin runtime, a Codex shim, or a direct bypass around work items, runs, leases, approvals, review, or health checks.

Version 1 adds a real `openrouter_api` executor and a budget-aware routing profile that can prefer OpenRouter for eligible tasks when the operator enables low-Codex-limit mode. The lane is disabled or unavailable until `OPENROUTER_API_KEY` and explicit budget limits are configured. It must fail closed on missing credentials, exhausted OpenRouter credits, unsupported task requirements, missing cost limits, ambiguous provider responses, or unsafe tool requests.

## Context Found

- `internal/executors/openrouter_api/adapter.go` exists but is a static placeholder. It advertises broker capabilities, returns unknown health, and cannot execute work.
- `config/executors.yaml` already registers `openrouter_api` as class `broker_executor` and lists it as a fallback on the default route.
- `config/models.yaml` already has `broker-default` with provider `openrouter`.
- `internal/executors/router` already supports preferred and fallback executor selection, enabled flags, capability checks, health checks, and routing refinements.
- `internal/runtime/jobs.Service` currently builds normal queued work with `AllowedClasses: [plan_backed_cli]` and `NeedsHeadlessPlan: true`, so broker/API lanes cannot be selected for standard work even when configured.
- `docs/contracts/executor-contract.md` explicitly keeps `plan_backed_cli`, `api_executor`, and `broker_executor` distinct; API and broker executors are not substitutes for a required harness-driver lane.
- `docs/adr/0001-canonical-authority.md` makes `config/executors.yaml`, `config/models.yaml`, SQLite runtime state, and the shared executor contract the authority for routing and execution.
- The repo-local binary command surface is `odin help`; this checkout's `./bin/odin --help` returned `unknown command: --help`, so proof should use current accepted command forms, not stale assumptions.

OpenRouter public docs verified on 2026-05-18 show that the primary API is OpenAI-compatible chat completions at `https://openrouter.ai/api/v1/chat/completions`, authenticated with `Authorization: Bearer <OPENROUTER_API_KEY>`. The models API exposes model ids, context length, pricing, and supported parameters, including tool support. The credits API exposes purchased credits and usage, and usage accounting can return token and cost details in responses.

## Goals

- Keep Odin useful when Codex Pro weekly limits are low.
- Reuse the existing executor, router, health, budget, job, and operator surfaces.
- Let the operator intentionally switch eligible work from Codex-backed CLI execution to OpenRouter-backed broker execution.
- Preserve policy boundaries: approvals, worktree leases, scoped work, review gates, and evidence still apply.
- Make cost and credit state explicit before any paid API dispatch.
- Record selected model, provider route, usage, cost, and budget evidence on the run.

## Non-Goals

- No browser automation against ChatGPT or Codex Pro usage pages.
- No attempt to infer Codex Pro weekly-limit state from undocumented local files.
- No replacement of `codex_headless`; it remains the preferred plan-backed CLI lane when healthy and available.
- No provider-native agent swarm, recursive delegation, or OpenRouter-owned runtime authority.
- No automatic spend without an explicit OpenRouter key and Odin budget caps.
- No autonomous broad tool execution through OpenRouter in v1.

## Approaches Considered

### 1. Real OpenRouter broker executor plus budget route profile

Implement `openrouter_api` as a real `broker_executor`, then add routing/profile controls that allow eligible work to prefer it when low-Codex-limit mode is active.

Pros: reuses current executor and router seams, fits ADR-0001, makes health and cost visible, and keeps Odin as runtime authority.

Cons: requires careful task requirement mapping because broker execution is not identical to plan-backed CLI execution.

Recommendation: use this approach.

### 2. Codex-compatible shim that pretends OpenRouter is `codex_headless`

Keep job dispatch unchanged and make the Codex lane call OpenRouter behind the scenes.

Pros: smallest apparent change.

Cons: violates executor class boundaries, hides cost and provider metadata, makes health misleading, and teaches Odin that a broker can satisfy `NeedsHeadlessPlan`.

Decision: reject.

### 3. Separate OpenRouter worker/proxy service

Add a standalone service that accepts Odin tasks and performs OpenRouter calls outside the executor catalog.

Pros: isolates provider code.

Cons: creates a parallel runtime surface, duplicates health/routing/budget logic, and makes operator proof harder.

Decision: reject for v1.

## Design

### Operator Mode

Add an operator-declared low-Codex-limit mode, represented as route policy rather than hidden runtime magic. The mode can be surfaced through an existing governance path such as an approved routing refinement or a thin command later, but the authority remains `config/executors.yaml`, `config/models.yaml`, active routing refinements, and runtime evidence.

V1 does not try to measure Codex Pro weekly-limit usage directly. The operator can enable the profile when Codex Pro is constrained. Odin can separately report `codex_headless` health and readiness, but a healthy Codex driver does not prove remaining subscription quota.

### OpenRouter Executor

Replace the static `openrouter_api` placeholder with a real executor that implements:

- `Health`: validates configured endpoint, API key presence, optional credit/usage endpoint access, and model availability.
- `Capabilities`: derives broker capability from configured model metadata and the OpenRouter models API where available.
- `RunTask`: maps `contract.TaskSpec` to OpenRouter chat completion messages and returns `contract.ExecutionResult`.
- `EstimateCost`: uses configured model pricing and budget hints when available, then reconciles actual usage from the response.
- `ResumeTask` and `CancelTask`: return explicit unsupported errors unless a later design adds durable provider-side continuations.

The executor uses `OPENROUTER_API_KEY` from the Odin runtime environment, but it must never include that key in logs, run metadata, health details, or evidence artifacts. The default base URL is `https://openrouter.ai/api/v1`, with an override only for tests or explicitly configured internal gateways.

### Task Requirement Mapping

Broker execution is eligible only when the task requirements allow `broker_executor` or do not require `plan_backed_cli` behavior. Standard work dispatch must stop hard-coding `AllowedClasses: [plan_backed_cli]` for every task.

The job service should derive requirements from task intent, project policy, delivery profile, and operator request:

- Tasks that need repo mutation, shell execution, worktree edits, local tests, or interactive CLI semantics continue to require `plan_backed_cli` or a future sandbox executor.
- Planning, research, review, summarization, classification, and other text-only phases may allow `broker_executor`.
- Build or mutation work can use OpenRouter only as a planning/review brain unless a later sandboxed tool-execution contract grants bounded tools.

This keeps "fully on OpenRouter" honest: Odin can continue the workflow by routing eligible cognitive phases to OpenRouter, while local mutation still requires an executor class that can actually touch the repo under Odin policy. If the operator wants all phases to avoid Codex Pro, the complementary implementation path is a non-Codex plan-backed or sandboxed executor for mutation phases, not pretending OpenRouter chat can run tests.

### Routing Profile

Add a named profile such as `codex_limit_fallback` that changes route preference for eligible task kinds:

- Planning/research/review/QA text phases: prefer `openrouter_api`, fall back to other healthy API/broker lanes if explicitly allowed.
- Mutation/build phases: keep `codex_headless` or other plan-backed/sandbox lanes unless task policy marks the phase as broker-eligible.
- Default mode remains unchanged unless the operator enables the profile.

Route decisions must record:

- route name
- selected executor
- whether fallback was used
- considered executors and rejection reasons
- selected OpenRouter model id
- budget cap
- estimated and actual cost when available

### Budget And Cost Guardrails

OpenRouter dispatch is blocked unless the task or active policy provides a maximum cost. The executor should also support a workspace-level daily or weekly spend ceiling before it is used unattended.

Required guards:

- Missing `OPENROUTER_API_KEY`: unavailable health, no dispatch.
- Missing cost cap: blocked before API call.
- Credit endpoint reports insufficient remaining credits: blocked before API call when the management key supports the check.
- Estimated cost exceeds cap: blocked before API call.
- Actual response usage exceeds expected envelope: record evidence and block further automatic retries.
- HTTP 401/403/429/5xx: fail with structured provider error and retryability metadata.

### Tool Policy

V1 OpenRouter execution should default to text-only. `TaskSpec.Tools.Mode` must be honored:

- `none` or empty: no tools are sent.
- Explicit allowed tools: only tools that Odin can represent safely in the provider request are sent.
- Broad or unknown tool requests: fail closed.

OpenRouter model metadata may say a model supports `tools`, but Odin still owns the tool permission boundary. Provider tool support is capability evidence, not permission.

### Runtime Evidence

Successful runs record an executor evidence artifact through the existing run evidence path. OpenRouter metadata should include:

- `executor_lane=openrouter_api`
- `executor_class=broker_executor`
- `openrouter_model=<model id>`
- `openrouter_provider=<provider route if returned>`
- `usage_prompt_tokens`
- `usage_completion_tokens`
- `usage_total_tokens`
- `usage_cost_credits` or `usage_cost_usd` when available
- `budget_max_cost_usd`

Sensitive request headers, API keys, raw prompts containing secrets, and provider account identifiers must not be persisted.

## Error Handling

The lane fails closed whenever credentials, routing, model support, budget, credits, provider response shape, or tool policy is ambiguous. The Work Item or Run Attempt should carry a specific blocked reason such as `openrouter_credentials_missing`, `openrouter_budget_required`, `openrouter_credit_check_failed`, `openrouter_model_unavailable`, `openrouter_tool_policy_unsupported`, or `executor_unavailable`.

Provider errors should preserve retry semantics:

- 401/403: non-retryable until operator fixes credentials or permissions.
- 429: retryable only if task policy allows delayed retry and cost caps remain valid.
- 5xx/network timeout: retryable with bounded backoff.
- invalid JSON or missing choices: non-successful provider response with captured safe details.

## Security Review

This design touches executor behavior, external API calls, secrets, budgets, and worker routing, so implementation is security-sensitive.

Security constraints:

- `OPENROUTER_API_KEY` is never allowlisted into arbitrary subprocess environments.
- Provider calls happen inside the `openrouter_api` executor, not through shell wrappers.
- Logs and evidence redact Authorization headers and any credential-looking fields.
- Tool execution remains Odin-owned; provider function calling cannot mutate local state unless a separate tool bridge is approved.
- API spend requires explicit budget caps and a configured route profile.
- Project mutation authority does not expand because the selected model changes.

## Testing And Proof

Implementation should include:

- Unit tests for OpenRouter request mapping, response parsing, error mapping, redaction, and budget blocking.
- Health tests for missing key, successful mocked model/credit checks, invalid credentials, and unavailable model.
- Router tests for `codex_limit_fallback` selection and rejection reasons.
- Job-service tests proving broker-eligible phases can select `openrouter_api` while mutation phases still require an appropriate executor class.
- Store/projection tests proving route, model, usage, and cost evidence are recorded without secrets.
- Contract docs update for the budget profile and OpenRouter execution boundary.

Real Odin proof should use a temporary `ODIN_ROOT` and no live spend by default:

1. Build a fresh `./bin/odin`.
2. Run `./bin/odin help` to prove the command surface.
3. Run `ODIN_ROOT=<temp> ./bin/odin doctor --json` and show `openrouter_api` unavailable when no key is configured.
4. Run mocked or fixture-backed health to show `openrouter_api` healthy without leaking keys.
5. Create broker-eligible work and prove `odin work dispatch --task <id> --json` selects `openrouter_api` under the fallback profile.
6. Run `odin work execute --task <id> --json` against the mocked executor and verify run evidence includes model, route, and budget metadata.
7. Run `odin healthcheck --json` and `odin runs show <id>` to prove operator-visible state.

Live OpenRouter spend is an optional final proof and requires explicit operator approval plus a low dollar cap.

## Remaining Risks

- Codex Pro weekly-limit state may remain operator-declared because there is no stable Odin-owned quota API.
- OpenRouter model availability, tool support, and pricing can change, so health and model metadata must be sampled instead of hard-coded.
- Chat completions alone cannot perform local repository mutations; full non-Codex delivery still needs a plan-backed non-Codex executor or sandboxed execution lane for mutation phases.
- Usage and credit endpoints may require different key permissions; the design must tolerate unavailable credit checks by blocking unattended paid dispatch unless policy explicitly allows response-only accounting.

## Implementation Handoff

The implementation plan should start with the smallest proven slice:

1. Make `openrouter_api` a real secret-safe executor with mocked HTTP tests.
2. Add budget-required blocking and response usage evidence.
3. Add broker-eligible route requirements for non-mutating phases.
4. Add the `codex_limit_fallback` route profile.
5. Prove the path through real `odin` commands with fixture-backed execution before any live API spend.
