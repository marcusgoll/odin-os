---
kind: skill
key: facts
title: Facts CLI
summary: Run the av/facts CLI for fact discovery, linting, validation, and project truth management.
status: active
version: "1.0.0"
enabled: true
tags:
  - fact
  - facts
  - validation
owners:
  - odin-core
strictness: adaptive
applies_to:
  - validation
  - project_contracts
  - repo_audit
scopes:
  - global
  - project
permissions:
  - repo.read
handler_type: command
handler_ref: scripts/skills/facts.sh
timeout_seconds: 30
input_schema:
  type: object
  properties:
    command:
      type: string
output_schema:
  type: object
---

# Facts CLI

## Purpose
Provide an Odin-invokable wrapper for the `facts` CLI so operators can quickly run
`facts` commands and inspect results in the same command surface.

## When to Use
Use this skill when you need a facts-driven truth audit, discovery pass, or project
verification without switching to the external `facts` workflow separately.

## Inputs
- `command` *(optional)*: Any `facts` subcommand string (for example `list`, `check`,
  `facts add ...`). If omitted, defaults to `list`.

## Procedure
- Parse the skill input payload.
- Resolve the target subcommand (defaulting to `list`).
- Invoke the `facts` executable with that subcommand.
- Return the captured result as structured JSON for `odin skills invoke`.

## Outputs
- `status`: `ok` when the command exits successfully, otherwise `error`.
- `summary`: short human-readable result label.
- `output`: JSON object containing:
  - `command`: the resolved `facts` command
  - `exit_code`: command exit status
  - `result`: stdout/stderr output text from the `facts` invocation
  - `installed`: whether `facts` was discoverable on PATH

## Constraints
- This skill only wraps the local `facts` CLI. It does not vendor package management
  or install the tool.
- Invalid or empty input defaults to `list`.
- If `facts` is unavailable, the skill returns a clear error payload without failing
  hard.

## Success Criteria
- `odin skills invoke facts` returns valid JSON with `status`, `summary`, and `output`.
- The skill appears in `./bin/odin skills list --json` and is invokable as a registered
  Odin skill.
