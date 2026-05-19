---
title: Daily Autonomy Proof Run Design
date: 2026-05-14
status: proposed
scope: odin-os live runtime, codex_headless executor, governed intake/work proof, browser boundary
---

# Daily Autonomy Proof Run Design

## Audit Summary

- Existing state:
  - `CONTEXT.md` already defines the canonical language: Intake Item, Work Item, Run Attempt, Approval Request, Operator Surface, Runtime Readiness, Browser Control, Trusted Browser Session, and Browser Intervention.
  - `docs/contracts/operational-autonomy.md` defines the autonomy gates. Odin may not claim autonomy unless a real executor lane completes durable work end to end, high-risk work is approval-gated, recovery state is persisted, and operator status explains queued, running, blocked, failed, and stalled work.
  - `docs/contracts/real-world-readiness.md` credits only `codex_headless` for bounded alpha execution, and only when `odin doctor --json` reports it healthy and real task dispatch proves execution through shared runtime routing.
  - `docs/contracts/executor-contract.md` defines the portable executor contract and the worker environment allowlist rule.
  - `docs/operations/actual-use-e2e.md` proves the isolated harness with a fixture Codex driver, not the live daily-autonomy path.
  - `docs/contracts/browser-session-handoff.md` is explicit that authenticated browser attachment fails closed and that profile updates are forbidden until a separate attended mutation contract exists.
  - Live stress testing created real PBS intake items, promoted them through review and approval, and started real `codex_headless` runs.
- Partial or contradictory state:
  - The live runtime can accept, classify, review, approve, and promote work, but the promoted run cannot complete while `codex_headless` is unavailable in the live execution environment.
  - `/readyz` correctly reports degraded readiness when no executor lane is healthy, but `odin doctor --json` can still report stale executor health from prior observations. This is production drift in the health readback path.
  - The live Codex driver was made more honest during diagnosis, but that hotfix lives in operator config and should become repo-owned release behavior.
- Missing pieces:
  - A durable Codex execution boundary that can run from the live Odin service without copying opaque operator credentials into the web/runtime container.
  - A live daily proof trigger and work template that proves real project work, not fixture completion.
  - A proof readback command or documented proof packet that ties together trigger, intake/work item, run, artifact, logs, and readiness.
  - A stale-health guard so readiness and doctor cannot credit an old executor observation.
  - An attended browser mutation contract for future X profile changes. This is intentionally out of scope for the first proof.
- Reusable pieces:
  - `odin intake raw create/process/review/approval`
  - `odin work status/dispatch/execute/retry`
  - `odin trigger upsert/audit`, `odin scheduler tick`
  - `odin review list/show/act`
  - `odin logs trail`
  - `odin status --json`, `odin doctor --json`, `/readyz`
  - Existing `codex_headless` adapter and driver protocol
  - Existing PBS project policy and read-only execution intent
  - Existing Browser Control session metadata and fail-closed authenticated attach behavior
- Relevant docs/ADRs:
  - `CONTEXT.md`
  - `docs/contracts/operational-autonomy.md`
  - `docs/contracts/real-world-readiness.md`
  - `docs/contracts/executor-contract.md`
  - `docs/contracts/browser-session-handoff.md`
  - `docs/contracts/live-driver-tools.md`
  - `docs/operations/actual-use-e2e.md`
  - `docs/briefings/2026-05-14-odin-os-production-readiness-test.md`
  - `docs/adr/0001-canonical-authority.md`
  - `docs/adr/0002-migration-policy.md`
- Relevant tests/commands:
  - Focused package tests from the live diagnosis:
    - `go test ./internal/runtime/projections -count=1`
    - `go test ./internal/app/lifecycle -run 'TestRunIntakeApprovalResolutionPromotesOrDeniesRiskyIntake|TestRunHealthCycleMarksReadyBeforeSlowNotificationRouting|TestServeHealthLoopRefreshesExecutorHealthAndRuntimeHeartbeat|TestRunStatusJSON' -count=1`
  - Live proof commands:
    - `which odin`
    - `realpath "$(which odin)"`
    - `odin status --json`
    - `odin doctor --json`
    - `curl http://127.0.0.1:5173/readyz`
    - `odin intake ...`
    - `odin work ...`
    - `odin runs --json`
    - `odin logs trail --task <task-key> --json`
- Blockers found:
  - `codex_headless` cannot complete live work until the Codex execution boundary is made durable and authenticated.
  - Browser profile mutation, including X profile bio update, is out of scope until a separate attended mutation contract is designed and approved.

## Existing State

The last live stress test proved Odin's control plane is useful but not yet daily-autonomous:

1. It found and fixed slow live readback by replacing the project transition fanout query.
2. It found and fixed startup readiness being blocked by notification routing.
3. It found and fixed intake-approved work missing acceptance criteria.
4. It created real PBS intake and work items.
5. It proved `codex_headless` execution reaches the live driver.
6. It exposed the current hard blocker: the live Codex lane lacks usable authentication in the execution environment.

The system should not be judged by isolated fixture E2E alone. The daily-autonomy proof must run through installed `odin`, persisted live runtime state, and a real project path.

## Reused Components

- **Runtime Readiness** remains the gate for dispatch. When readiness is degraded, worker dispatch must stay paused.
- **Real executor lane** remains `codex_headless`; no second executor should be credited for the first proof.
- **Work Item and Run Attempt** remain the durable execution state.
- **Approval Request and review queue** remain the high-risk gate.
- **Automation Trigger** remains the scheduler surface. It creates governed work instead of launching execution directly.
- **Logs and context packets** remain the evidence trail for failures and handoffs.
- **Browser Control** remains read-only for the first proof.

## New Components

### 1. Host-Side Codex Worker Boundary

Add a host-side supervised worker path for `codex_headless` execution. The worker runs on the host where Codex CLI auth already belongs, accepts structured JSON task specs, returns the existing driver JSON response, and is invoked by the live Odin service through an explicit allowlisted command or local socket boundary.

This is not a new executor type. It is a safer deployment shape for the existing `codex_headless` lane.

### 2. Executor Health Freshness Gate

Tighten executor health so `doctor`, `status`, and `/readyz` agree about whether `codex_headless` is currently usable. A stale healthy observation must not keep the lane credited after the driver starts reporting unavailable.

### 3. Daily Autonomy Proof Trigger

Add one configured proof trigger for a real read-only PBS task:

- Project: `pbs`
- Execution intent: `read_only`
- Title: `Daily autonomy proof: PBS documentation cleanup audit`
- Acceptance criteria:
  - Odin materializes or accepts the work through a governed surface.
  - Work has persisted acceptance criteria.
  - Runtime dispatch starts one run through `codex_headless`.
  - The run completes with a concise documentation cleanup recommendation or fails with a classified operator-visible reason.
  - Proof can be read back through installed `odin` commands without direct DB edits.

### 4. Daily Autonomy Proof Packet

Add a small readback shape, either as documentation plus commands or a CLI subcommand if the existing surfaces become too scattered. The first implementation should prefer documentation and existing commands. Only add a command if the proof remains too hard to inspect.

Minimum proof packet fields:

- trigger key or intake key
- work item key
- run id
- executor key
- project key
- execution intent
- task status
- run status
- artifact paths or artifact JSON
- relevant log trail command
- readiness snapshot before and after
- unproven boundaries

## Why New Components Are Necessary

The existing runtime already has the right control-plane shape. The missing part is a trustworthy live executor boundary and a repeatable proof packet.

Container-local Codex auth would be a fast repair, but it makes the web/runtime container a credential home. That is not the durable operating model for daily autonomy. A host-side worker keeps Codex credentials where the operator already manages Codex, while Odin retains policy, scheduling, task state, and audit authority.

The stale-health gate is necessary because the current live readback can disagree: `/readyz` reports degraded while `doctor` may still show stale healthy executor state. Daily autonomy cannot rely on stale readiness.

## Locked Domain Decisions

1. **Daily Autonomy Proof Run** is the canonical term for the first real daily execution proof.
2. The first proof is **single-project read-only live autonomy**, not broad production autonomy.
3. The pilot project is `pbs`.
4. The credited executor lane remains `codex_headless`.
5. Odin must not claim autonomy unless installed `odin` can prove a completed live run through persisted runtime state.
6. X profile update is not part of this proof. It requires a future attended browser mutation contract.
7. Browser Control remains read-only in this design.
8. Host-side supervised Codex execution is the selected durable credential boundary.
9. Container-local Codex login is allowed only as an emergency/manual diagnostic, not as the daily-autonomy architecture.

## Selected Design

### Approach 1 - Host-Side Supervised Codex Worker

- Reuses:
  - `codex_headless` executor contract
  - JSON driver request/response shape
  - existing runtime routing, task, run, and review surfaces
  - existing worker environment allowlist pattern
- Adds:
  - host-side command or local service boundary for live Codex execution
  - health probe that exercises `codex login status` and a minimal non-mutating Codex smoke path when safe
  - proof trigger and proof packet
- Tradeoffs:
  - More operational plumbing than putting auth inside the container.
  - Cleaner secret ownership and rollback.
- Risks:
  - Local socket or command boundary must be strictly allowlisted.
  - The worker must not inherit broad secrets or uncontrolled environment.
  - Timeouts and output capture must remain bounded.
- Test/verification shape:
  - unit tests for health freshness and unavailable-driver behavior
  - driver contract tests for host-worker JSON
  - live proof with installed `odin`
- Rollout/migration shape:
  - ship as disabled until configured
  - prove health unavailable without worker
  - enable worker on host
  - prove `doctor`, `status`, and `/readyz`
  - run one PBS daily proof
- Recommendation strength: Strong

### Approach 2 - Container-Local Codex Auth

- Reuses:
  - existing `/config/odin-codex-live-driver.sh`
  - current `odin-overseer` container
- Adds:
  - credential provisioning into `/state/codex-home`
- Tradeoffs:
  - Fastest path to green execution.
  - Makes the container a credential-bearing runtime.
- Risks:
  - Secret lifecycle is less clear.
  - Backup/restore and container replacement may copy or strand auth.
  - Operators may over-credit the quick fix as durable autonomy.
- Test/verification shape:
  - live login status
  - live dispatch smoke
  - fail-closed missing-auth proof
- Rollout/migration shape:
  - manual login into container home
  - document as temporary only
- Recommendation strength: Weak

### Approach 3 - API Executor Instead of Codex CLI

- Reuses:
  - executor routing model
  - provider readiness envelope
- Adds:
  - real `openai_api` RunTask implementation
- Tradeoffs:
  - Cleaner container runtime if API keys are provisioned correctly.
  - Larger implementation and policy surface.
- Risks:
  - Introduces a second credited lane before the first lane is stabilized.
  - Changes the proof target from "Odin can run Codex-style daily tasks" to "Odin can call an API executor".
- Test/verification shape:
  - new provider adapter tests
  - secret-safe config tests
  - real dispatch proof
- Rollout/migration shape:
  - later provider promotion slice
- Recommendation strength: Medium for future work, weak for this proof

## Rejected Alternatives

- **Treat fixture `make odin-actual-use-e2e` as the proof.**
  - Rejected because it proves harness behavior, not live daily execution.
- **Add a parallel daily-proof script outside Odin.**
  - Rejected because it bypasses the Operator Surface and would duplicate runtime authority.
- **Update X profile bio as part of this proof.**
  - Rejected because current Browser Control explicitly forbids profile updates and authenticated session attachment is not implemented.
- **Credit stale executor health.**
  - Rejected because autonomy requires current live readiness, not historical healthy observations.

## Prototype Verdict

No prototype is needed. The live stress test already answered the design risk:

- Odin's governed intake/work path works far enough to start real runs.
- The current failure is the live executor boundary, not the data model.
- Browser mutation is contract-blocked and should not be prototyped as part of this slice.

No prototype artifacts were created.

## Test And Verification Plan

### Local focused tests

- `go test ./internal/executors/codex -count=1`
- `go test ./internal/executors/drivers -count=1`
- `go test ./internal/runtime/health -count=1`
- `go test ./internal/app/lifecycle -run 'TestRunStatusJSON|TestRunHealthCycleMarksReadyBeforeSlowNotificationRouting|TestRunIntakeApprovalResolutionPromotesOrDeniesRiskyIntake' -count=1`

### Repo-owned verification

- `make build`
- `make odin-actual-use-e2e`

### Live operator proof

All live proof must use installed `odin` unless explicitly proving a freshly built repo-local binary before release.

Required sequence:

```sh
which odin
realpath "$(which odin)"
odin doctor --json
odin status --json
curl -sS -w '\nreadyz_http=%{http_code}\n' http://127.0.0.1:5173/readyz
odin trigger show daily-autonomy-pbs-docs-proof --json
odin scheduler tick now=<controlled-due-time> recovery=false --json
odin work status --json
odin runs --json
odin logs trail --task <daily-proof-task-key> --json
```

Pass condition:

- `doctor`, `status`, and `/readyz` agree that `codex_headless` is usable before dispatch.
- The proof work item is read-only and has acceptance criteria.
- One run starts through `codex_headless`.
- The run completes and records an artifact, or fails with a classified reason that appears in `review list` and `logs trail`.
- If the run fails because of missing auth, missing worker, or stale health, Odin reports degraded readiness and dispatch is paused.

## Documentation Changes

This spec is the first design artifact. Implementation should update:

- `docs/contracts/real-world-readiness.md` with the host-side worker boundary once implemented.
- `docs/contracts/executor-contract.md` with any new driver invocation boundary and environment allowlist.
- `docs/operations/actual-use-e2e.md` or a new operations note for the live daily proof command sequence.
- `docs/briefings/` with the final live proof result after implementation.

No ADR is required yet. This design deepens existing authority and does not create a new architectural authority. If implementation chooses a long-running host service instead of a direct allowlisted command, an ADR may become appropriate.

## Rollout / Migration Notes

1. Preserve current fail-closed state until a real worker is configured.
2. Implement health freshness first so operators do not see stale green readiness.
3. Add the host-side worker boundary behind explicit config.
4. Prove unavailable health when worker config or Codex auth is missing.
5. Enable worker on the host.
6. Prove current health through `doctor`, `status`, and `/readyz`.
7. Add or configure the daily PBS proof trigger.
8. Run one proof manually with controlled scheduler time.
9. Only after one successful proof, enable the recurring cadence.

Rollback:

- Disable the worker config.
- Disable the proof trigger.
- Confirm `status` shows dispatch paused if no executor remains healthy.
- Keep failed proof work in `review` instead of deleting it.

## Open Blockers

- The host-side worker command or service boundary must be selected during implementation. The design prefers an allowlisted host command first because it is smaller than a daemon.
- The live environment must have a usable host Codex login for the worker account.
- Current uncommitted hotfixes from the live diagnosis must be reconciled before a clean PR.
- X profile mutation remains blocked by Browser Control policy and is not part of this goal.

## Planning Handoff

Implementation should be split into two PR-sized goals:

1. Make executor health truthful and add the host-side `codex_headless` worker boundary.
2. Add the daily PBS autonomy proof trigger/readback and prove a completed run.

The first goal is the only implementation-ready handoff below. The second goal depends on a healthy worker lane from the first goal.

## Codex Goal Handoff

Create Goals

Goal: Implement truthful codex_headless live worker readiness in /home/orchestrator/odin-os using the approved design at docs/superpowers/specs/2026-05-14-daily-autonomy-proof-design.md.

Outcome:
Odin's live readiness must only credit codex_headless when the configured live worker can actually run through the existing Codex executor contract. Missing worker config, missing command, missing Codex auth, invalid JSON, timeout, or failed health must make doctor/status/readyz report unavailable or degraded consistently, with worker dispatch paused.

Boundaries:
- Work only inside internal/executors/codex, internal/executors/drivers, internal/runtime/health, internal/app/lifecycle, config/docs needed for the worker boundary, and focused tests unless evidence shows a necessary adjacent change.
- Reuse the existing codex_headless executor contract, JSON driver shape, runtime health service, and worker dispatch readiness model.
- Do not add a second executor lane, sidecar task queue, or direct DB mutation path.
- Do not store OpenAI/Codex secrets in repo files, events, logs, PRs, or docs.
- Keep Browser Control and X profile mutation out of scope.
- Keep the work PR-sized.

Iteration policy:
- Make atomic commits that each leave the repo coherent.
- After each meaningful change, run the narrowest relevant check.
- If a check fails, diagnose and fix in a follow-up atomic commit.
- Keep a short progress note of what changed, what was verified, and what remains.

Required proof:
- go test ./internal/executors/codex ./internal/executors/drivers ./internal/runtime/health -count=1
- go test ./internal/app/lifecycle -run 'TestRunStatusJSON|TestRunHealthCycleMarksReadyBeforeSlowNotificationRouting' -count=1
- make build
- With the live worker intentionally unavailable, installed or freshly deployed odin must show codex_headless unavailable/degraded consistently through: odin doctor --json, odin status --json, and curl /readyz.
- With the worker configured and Codex auth available, run one harmless read-only driver smoke through odin-owned execution and show doctor/status/readyz credit codex_headless consistently.

Delivery:
- Open a PR with Summary, Proven, Unproven, Risks, and Commands Run.
- Include a security review section for executor command, environment, and credential handling.
- Monitor remote checks when available.
- Fix check failures in follow-up atomic commits.
- Merge only if checks pass and repo policy permits.

Stop condition:
Stop and report blockers if Codex auth cannot be provided on the host, the only viable design requires storing credentials in repo or public container config, health/readiness disagreement cannot be reproduced, verification cannot run, or the implementation would widen Browser Control or X mutation scope.
