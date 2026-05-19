---
title: Odin OS Production Readiness Daily Check
date: 2026-05-17
status: reviewed-with-gaps
scope: live automation trigger materialization readback
---

# Odin OS Production Readiness Daily Check

## Current State

The live `production-readiness-daily-check` automation trigger is enabled for
`odin-core`. Installed `odin trigger show production-readiness-daily-check
--json` reports the rule summary as "Daily read-only production readiness
review for Odin OS operator surface" with `execution_intent` set to
`read_only`.

The latest materialization is task `158`:
`automation-production-readiness-daily-check-7f825e27318049d3`.

## What Already Exists

- `odin trigger show production-readiness-daily-check --json` gives bounded
  trigger state, including materialization key, last Work Item, and next
  eligible time.
- `odin jobs --json` shows task `158` as `queued`, `work_kind` as
  `automation_trigger`, `execution_intent` as `read_only`, and
  `execution_intent_source` as `trigger`.
- `odin runs --json` shows run `1048` for task `158` with status
  `interrupted`.
- `odin review show failed-work:158 --json` exposes the governed recovery path:
  allowed actions are `retry` and `follow-up`.

## Gaps

- Installed `odin trigger audit production-readiness-daily-check --json` did
  not return promptly on the live runtime before being terminated.
- Installed `odin overview --json` also did not return promptly on the live
  runtime before being terminated.
- Task `158` has not completed the production-readiness review. It is queued
  after an interrupted first run.

## Reuse Plan

Keep the existing trigger, job, run, and review surfaces as the operator path.
Trigger materialization should continue to create Work Items only; retry or
follow-up must continue through `odin review` or `odin work` policy gates.

## New Additions

The repo-local trigger audit implementation now reads only the matched
automation trigger event stream instead of scanning all runtime events.

## Why New Additions Are Necessary

The daily check requires reviewing the trigger materialization. On the live
runtime, the existing audit command was too broad to use reliably because it
loaded the full event log before filtering. The change keeps the same command
surface and narrows only the existing read model query.

## Real odin E2E Verification

Read-only commands run from `/home/orchestrator/odin-os` on 2026-05-17:

| Check | Command | Result |
| --- | --- | --- |
| Binary identity | `which odin` | `/home/orchestrator/.local/bin/odin` |
| Trigger readback | `odin trigger show production-readiness-daily-check --json` | Enabled trigger; last work item `automation-production-readiness-daily-check-7f825e27318049d3`; materialization key `default:production-readiness-daily-check:schedule:due-20260516t150000z`; next eligible at `2026-05-17T15:00:00Z` |
| Work queue readback | `odin jobs --json` | Task `158` is queued read-only automation-trigger work |
| Run readback | `odin runs --json` | Run `1048` for task `158` is `interrupted` |
| Governed recovery readback | `odin review show failed-work:158 --json` | Recovery remains governed with `retry` and `follow-up` only |

## Remaining Risks

- The live installed binary has not been rebuilt with the narrowed trigger
  audit query.
- Full repo build and lifecycle tests are currently blocked by unrelated
  unresolved symbols in dirty `internal/app/lifecycle/review*.go` files.
- No external systems were mutated during this review.

## Best operating rule going forward

Use bounded trigger, job, run, and review readbacks for daily production
readiness checks. Do not retry trigger-produced work directly; inspect the
materialization and act only through the governed review or work policy path.
