# Odin OS Agent Rules

## Canonical Repo

Work inside `odin-os`.

`odin-orchestrator` is a migration source only and is being phased out. Do not treat it as the primary implementation target or runtime root unless the user explicitly asks for legacy migration work.

## Command Policy

- Use `odin ...` for all operator-facing commands and runtime proofs.
- Before command execution, verify `which odin` resolves to the intended binary.
- Use `./bin/odin ...` only for explicit repo-local build verification after a fresh build.

## Reuse and Verification Rules

Before implementing any Odin feature, Codex must first audit the existing repo state.

Instruction precedence for Codex workers:

1. System and developer instructions from the current Codex session.
2. Repo-local `AGENTS.md` in this directory.
3. Parent `/home/orchestrator/AGENTS.md` when working from this machine.
4. `WORKFLOW.md`.
5. `CONTEXT.md`, `docs/adr/`, `docs/architecture/ADR-*.md`, `docs/contracts/`, and task-specific plans.

If these sources conflict, preserve safety and existing runtime behavior first, then stop and document the conflict before editing.

Required steps:

1. Identify existing commands, services, contracts, registries, schemas, docs, and tests related to the requested feature.
2. Summarize what already exists, what is partial, and what is missing.
3. Prefer extending or repairing existing Odin structures over creating new parallel ones.
4. Do not introduce duplicate abstractions, overlapping command groups, or redundant registries without explicit justification.
5. If a repo-owned `odin` command exists for the target behavior, use it for verification.
6. Verification is incomplete unless the real `odin` command path is exercised where applicable.

Brownfield defaults:

- Prefer modifying or deepening existing modules over creating duplicate modules.
- Prefer thin adapters over parallel systems.
- Do not create new shims unless no existing integration point works.
- Do not rename, move, or delete files without a migration reason.
- Do not delete existing skills, agents, shims, scripts, registry assets, or legacy migration references without inventory and explicit approval.
- Add characterization tests before refactoring risky behavior.
- Maintain backward compatibility unless a ticket explicitly removes it.
- Keep `cmd/odin`, `internal/app/lifecycle`, `internal/store/sqlite`, `internal/executors`, `internal/vcs`, `registry`, and top-level `odin ...` proofs as the default architectural center unless an ADR says otherwise.

Security-sensitive changes touching runners, executors, shims, shell wrappers, process execution, filesystem mutation, worktree cleanup, GitHub tokens, GitHub APIs, secrets, deployment, worker sandboxing, approval policy, or command allowlists must include an explicit security review section.

Every implementation output must include:

- Existing state found
- Reused components
- New components added
- Why new components were necessary
- Real `odin` command E2E checks performed

## Odin Task Report Format

Every Odin phase or task report must include:

- Current State
- What Already Exists
- Gaps
- Reuse Plan
- New Additions
- Why New Additions Are Necessary
- Real odin E2E Verification
- Remaining Risks
- Best operating rule going forward

## Required Sequence

For Odin tasks, follow this sequence:

1. Audit
2. Verify
3. Reuse
4. Refactor if needed
5. Create only what is missing
6. Prove it through real `odin` commands

## Repository Hygiene and Anti-Bloat Rules

These rules keep the repo fast, the history clean, and the agent context focused. Violations must be corrected immediately; do not let hygiene debt accumulate across sessions.

### Branch Discipline

- Delete feature branches from origin after merge. Do not leave , , , or  branches sitting on the remote once their PR is merged.
- No debug or scratch branches on origin. Personal experiments stay local.
- Before creating a new branch, check whether an existing open branch already covers the work.

### No Binaries or Generated Output in History

- Never commit compiled binaries: , , , , , ,  (the Go test binary, not  source).
- Never commit build artifacts: ,  (unless explicitly vendoring), , , .
- Never commit generated mocks, protobufs, or Swagger docs unless the generation tooling is unavailable to CI. Prefer generating at build time.
- If a binary or large generated file is accidentally committed, remove it and rewrite history with  before pushing.

### Temp and Backup Files

- Do not commit , , , , , , .
- Do not commit , , or session dumps unless they are fixtures in a  directory.
- Do not commit editor or IDE directories: ,  (except workspace settings explicitly needed by the team), .

### Go Build Cache and Modules

- Do not commit the Go module download cache or build cache.
-  and  are required; everything under  is not.
- When running  with , , or , output to  or  the artifact.

### Docker and Runtime Hygiene

- Do not commit Docker image tarballs, layer caches, or  exports.
- Do not commit SQLite databases, BoltDB files, or local state stores unless they are seed fixtures under version control by design.
- Keep  and local  files out of the repo unless they are template examples.

### Session Ephemera

- Do not commit migration scripts, one-off SQL files, or ad-hoc shell scripts unless they land in a permanent  or  directory with a documented purpose.
- Do not commit raw API response dumps, HTML scrapes, or JSON exports from manual testing.

### Hygiene Gate and Audit Trigger

Run a hygiene check before any significant push or release:

- If  grows past 100 MB, audit for committed binaries or large generated files.
- If more than 10 merged branches remain on origin, prune them.
- If any binary or build artifact appears in , remove it and fix .
- If any file over 5 MB appears in the working tree without a  or fixture justification, question it.

Corrective action is mandatory; do not treat hygiene warnings as optional cleanup tasks.

### AGENTS.md Self-Update

- If you modify any hygiene rule, workflow, or structural convention in this file, update  directly and commit the change as part of the same PR.
- Do not append duplicate sections. If a section already exists, edit it in place.

## Repository Hygiene and Anti-Bloat Rules

These rules keep the repo fast, the history clean, and the agent context focused. Violations must be corrected immediately; do not let hygiene debt accumulate across sessions.

### Branch Discipline

- Delete feature branches from origin after merge. Do not leave codex/*, odin/*, fix/*, or factory/* branches sitting on the remote once their PR is merged.
- No debug or scratch branches on origin. Personal experiments stay local.
- Before creating a new branch, check whether an existing open branch already covers the work.

### No Binaries or Generated Output in History

- Never commit compiled binaries: odin, bin/odin, *.exe, *.so, *.dll, *.a, *.test (the Go test binary, not *_test.go source).
- Never commit build artifacts: dist/, vendor/ (unless explicitly vendoring), coverage.out, *.prof, *.trace.
- Never commit generated mocks, protobufs, or Swagger docs unless the generation tooling is unavailable to CI. Prefer generating at build time.
- If a binary or large generated file is accidentally committed, remove it and rewrite history with git-filter-repo before pushing.

### Temp and Backup Files

- Do not commit *.tmp, *.bak, *.swp, *.swo, *~, .DS_Store, Thumbs.db.
- Do not commit *.log, *.debug, or session dumps unless they are fixtures in a testdata/ directory.
- Do not commit editor or IDE directories: .idea/, .vscode/ (except workspace settings explicitly needed by the team), .cursor/.

### Go Build Cache and Modules

- Do not commit the Go module download cache or build cache.
- go.sum and go.mod are required; everything under $(go env GOPATH)/pkg is not.
- When running go test with -coverprofile, -cpuprofile, or -memprofile, output to /tmp/ or .gitignore the artifact.

### Docker and Runtime Hygiene

- Do not commit Docker image tarballs, layer caches, or docker save exports.
- Do not commit SQLite databases, BoltDB files, or local state stores unless they are seed fixtures under version control by design.
- Keep docker-compose.override.yml and local .env files out of the repo unless they are template examples.

### Session Ephemera

- Do not commit migration scripts, one-off SQL files, or ad-hoc shell scripts unless they land in a permanent scripts/ or hack/ directory with a documented purpose.
- Do not commit raw API response dumps, HTML scrapes, or JSON exports from manual testing.

### Hygiene Gate and Audit Trigger

Run a hygiene check before any significant push or release:

- If .git/ grows past 100 MB, audit for committed binaries or large generated files.
- If more than 10 merged branches remain on origin, prune them.
- If any binary or build artifact appears in git ls-files, remove it and fix .gitignore.
- If any file over 5 MB appears in the working tree without a testdata/ or fixture justification, question it.

Corrective action is mandatory; do not treat hygiene warnings as optional cleanup tasks.

### AGENTS.md Self-Update

- If you modify any hygiene rule, workflow, or structural convention in this file, update AGENTS.md directly and commit the change as part of the same PR.
- Do not append duplicate sections. If a section already exists, edit it in place.

## Repository Hygiene and Anti-Bloat Rules

These rules keep the repo fast, the history clean, and the agent context focused. Violations must be corrected immediately; do not let hygiene debt accumulate across sessions.

### Branch Discipline

- Delete feature branches from origin after merge. Do not leave codex/*, odin/*, fix/*, or factory/* branches sitting on the remote once their PR is merged.
- No debug or scratch branches on origin. Personal experiments stay local.
- Before creating a new branch, check whether an existing open branch already covers the work.

### No Binaries or Generated Output in History

- Never commit compiled binaries: odin, bin/odin, *.exe, *.so, *.dll, *.a, *.test (the Go test binary, not *_test.go source).
- Never commit build artifacts: dist/, vendor/ (unless explicitly vendoring), coverage.out, *.prof, *.trace.
- Never commit generated mocks, protobufs, or Swagger docs unless the generation tooling is unavailable to CI. Prefer generating at build time.
- If a binary or large generated file is accidentally committed, remove it and rewrite history with git-filter-repo before pushing.

### Temp and Backup Files

- Do not commit *.tmp, *.bak, *.swp, *.swo, *~, .DS_Store, Thumbs.db.
- Do not commit *.log, *.debug, or session dumps unless they are fixtures in a testdata/ directory.
- Do not commit editor or IDE directories: .idea/, .vscode/ (except workspace settings explicitly needed by the team), .cursor/.

### Go Build Cache and Modules

- Do not commit the Go module download cache or build cache.
- go.sum and go.mod are required; everything under $(go env GOPATH)/pkg is not.
- When running go test with -coverprofile, -cpuprofile, or -memprofile, output to /tmp/ or .gitignore the artifact.

### Docker and Runtime Hygiene

- Do not commit Docker image tarballs, layer caches, or docker save exports.
- Do not commit SQLite databases, BoltDB files, or local state stores unless they are seed fixtures under version control by design.
- Keep docker-compose.override.yml and local .env files out of the repo unless they are template examples.

### Session Ephemera

- Do not commit migration scripts, one-off SQL files, or ad-hoc shell scripts unless they land in a permanent scripts/ or hack/ directory with a documented purpose.
- Do not commit raw API response dumps, HTML scrapes, or JSON exports from manual testing.

### Hygiene Gate and Audit Trigger

Run a hygiene check before any significant push or release:

- If .git/ grows past 100 MB, audit for committed binaries or large generated files.
- If more than 10 merged branches remain on origin, prune them.
- If any binary or build artifact appears in git ls-files, remove it and fix .gitignore.
- If any file over 5 MB appears in the working tree without a testdata/ or fixture justification, question it.

Corrective action is mandatory; do not treat hygiene warnings as optional cleanup tasks.

### AGENTS.md Self-Update

- If you modify any hygiene rule, workflow, or structural convention in this file, update AGENTS.md directly and commit the change as part of the same PR.
- Do not append duplicate sections. If a section already exists, edit it in place.
