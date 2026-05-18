# Git Worktrees Contract

## Purpose

Phase 09 defines how Odin allocates task-owned branches, mutable worktrees, and durable leases for managed Git projects.

## Branch Naming

Mutable task branches use this format:

`odin/<project-key>/task-<task-id>/run-<run-id>/try-<n>`

Rules:

- branch names belong to tasks, not agents
- project keys are sanitized to lowercase dash-separated segments
- retry attempts increment `try-<n>`

## Worktree Roots

Immediate implementation default:

- `~/.config/superpowers/worktrees/odin-os/`

Long-term documented defaults:

- local development: `~/.local/share/superpowers/worktrees/odin-os/`
- homelab and server runtime: `/var/odin/worktrees/odin-os/`

## Worktree Paths

Mutable worktrees use this format:

`<root>/<project-key>/task-<task-id>/run-<run-id>/try-<n>`

Mutable worktrees must live outside the canonical repo root.

## Mutating Execution

Mutating managed-project task runs must execute from a task-owned mutable
worktree lease on a task-owned branch. Odin records the authoritative sandbox
metadata on executor evidence before dispatch:

- `requires_isolated_worktree=true`
- `sandbox_mode=workspace-write`
- `production_access=none`
- `worktree_lease_id`
- `worktree_lease_mode=mutable`
- `repo_root`
- `worktree_path`
- `branch_name`

Executor callers do not own these fields. Odin derives them from the admitted
task, project, and active worktree lease, then scrubs and rewrites any
caller-provided sandbox metadata before recording executor evidence.

Delegated mutating child workers attach the same lease identity back to the
delegation record through `worktree_lease_id` and `branch_name`, so companion
swarm readback can show which isolated branch produced the result after the
run has released its active lease.

## Read-only Tasks

Read-only tasks do not allocate:

- mutable branch
- mutable worktree
- mutable lease
