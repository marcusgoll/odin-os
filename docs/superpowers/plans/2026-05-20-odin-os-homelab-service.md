# Odin OS Homelab Persistent Service — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use `superpowers:subagent-driven-development` for task-by-task execution or `superpowers:executing-plans` for inline execution. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Deploy `odin-os` as a systemd user service on the homelab, enable the skill router, and verify end-to-end.

**Source of Truth:** `docs/superpowers/specs/2026-05-20-odin-os-homelab-service-design.md`

**Architecture:** Worktree-as-live deployment via symlink; systemd user unit with env-file; config change committed to `main` so deployments don't drift.

**Tech Stack:** Go binary, systemd user unit, SQLite, OpenRouter API.

**Verification Strategy:** Service status check, `odin doctor`, and a real `odin do` router match.

**Approval Source:** User-approved spec (`6e19424`).

---

## File Map

- **Modify:** `config/odin.yaml`
  - Current: `router.enabled: false`, `model_key: gpt-5.4`
  - Planned change: `router.enabled: true`, `model_key: openrouter-kimi-k2-6`

- **Create (on homelab):** `~/.config/odin/odin-os.env`
  - Responsibility: Runtime secrets and API configuration for the service
  - Used by: systemd `odin-os.service` via `EnvironmentFile=`

- **Create (on homelab):** `~/.config/systemd/user/odin-os.service`
  - Responsibility: systemd user unit definition
  - Used by: `systemctl --user enable --now odin-os`

- **Create (on homelab):** `~/odin-os-live` (symlink)
  - Responsibility: Stable path to the live binary and config
  - Points to: `/home/orchestrator/.config/superpowers/worktrees/odin-os/main-synced`

---

## Task 1: Commit router config change

**Purpose:** Enable the skill router by default so deployed environments match the homelab intent.

**Files:**
- Modify: `config/odin.yaml`

**Acceptance Criteria:**
- [ ] `router.enabled` is `true`
- [ ] `model_key` is `openrouter-kimi-k2-6`
- [ ] Config loads without validation errors

- [ ] **Step 1: Modify config**

  Edit `config/odin.yaml`:

  ```yaml
  router:
    enabled: true
    model_key: openrouter-kimi-k2-6
    high_confidence_threshold: 0.85
    medium_confidence_threshold: 0.60
    max_retries: 1
  ```

- [ ] **Step 2: Verify config loads**

  Run:

  ```bash
  cd /tmp/odin-os-local && go build -o bin/odin ./cmd/odin
  cd /tmp/odin-os-local && ./bin/odin doctor 2>&1 | head -5
  ```

  Expected: No config-related errors.

- [ ] **Step 3: Commit**

  ```bash
  cd /tmp/odin-os-local && git add config/odin.yaml
  cd /tmp/odin-os-local && git commit -m "config: enable skill router by default with openrouter-kimi-k2-6"
  cd /tmp/odin-os-local && git push origin main
  ```

---

## Task 2: Clean up old orchestrator services on homelab

**Purpose:** Remove stale `odin-orchestrator` systemd units so they stop conflicting and failing.

**Files:** None (homelab ops only)

**Acceptance Criteria:**
- [ ] No `odin-orchestrator` units remain active or in `/etc/systemd/system/`
- [ ] `systemctl daemon-reload` applied

- [ ] **Step 1: Stop and disable old units**

  Run on homelab:

  ```bash
  ssh homelab "systemctl stop odin.service odin-engine.service odin-dropbox.service odin-keepalive.service odin-post-maintenance.service odin-slack-gateway.service odin-content-fetcher.service 2>/dev/null; echo done"
  ssh homelab "systemctl disable odin.service odin-engine.service odin-dropbox.service odin-keepalive.service odin-post-maintenance.service odin-slack-gateway.service odin-content-fetcher.service 2>/dev/null; echo done"
  ```

- [ ] **Step 2: Remove stale service files**

  Run on homelab:

  ```bash
  ssh homelab "sudo rm -f /etc/systemd/system/odin*.service /etc/systemd/system/odin*.timer /etc/systemd/system/odin-worker-shim@*.service"
  ssh homelab "sudo systemctl daemon-reload"
  ```

- [ ] **Step 3: Verify cleanup**

  Run on homelab:

  ```bash
  ssh homelab "systemctl list-units --type=service | grep odin || echo 'clean'"
  ```

  Expected: Only `odin-os.service` (after Task 4) or empty output.

---

## Task 3: Prepare homelab deployment directory and env file

**Purpose:** Create the live symlink, env file, and pull latest `main` so the binary is current.

**Files:**
- Create (homelab): `~/odin-os-live` (symlink)
- Create (homelab): `~/.config/odin/odin-os.env`

**Acceptance Criteria:**
- [ ] Symlink exists and points to the worktree
- [ ] Env file exists with required variables
- [ ] Binary rebuilt from latest `main`

- [ ] **Step 1: Create symlink**

  Run on homelab:

  ```bash
  ssh homelab "ln -sfn /home/orchestrator/.config/superpowers/worktrees/odin-os/main-syncd ~/odin-os-live"
  ```

- [ ] **Step 2: Pull latest main and rebuild**

  Run on homelab:

  ```bash
  MAIN_WT="/home/orchestrator/.config/superpowers/worktrees/odin-os/main-synced"
  GO_BIN="/home/orchestrator/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.25.0.linux-amd64/bin/go"
  ssh homelab "cd $MAIN_WT && git fetch origin && git reset --hard origin/main && $GO_BIN build -o bin/odin ./cmd/odin && echo 'BUILD OK'"
  ```

- [ ] **Step 3: Create env file**

  Run on homelab:

  ```bash
  ssh homelab "mkdir -p ~/.config/odin && cat > ~/.config/odin/odin-os.env << 'EOF'
  ODIN_ROOT=/home/orchestrator/.local/state/odin-os
  ODIN_HTTP_ADDR=127.0.0.1:9444
  OPENROUTER_API_ENDPOINT=https://openrouter.ai/api/v1/chat/completions
  OPENROUTER_API_KEY=${OPENROUTER_API_KEY}
  ODIN_ADMIN_TOKEN=$(openssl rand -hex 32)
  ODIN_EMAIL_ACTION_SENDMAIL_PATH=/usr/bin/msmtp
  ODIN_EMAIL_ACTION_RECIPIENT=marcusgoll@gmail.com
  EOF"
  ```

- [ ] **Step 4: Verify**

  Run on homelab:

  ```bash
  ssh homelab "ls -la ~/odin-os-live && ls -la ~/.config/odin/odin-os.env && ~/odin-os-live/bin/odin --help 2>&1 | head -3"
  ```

  Expected: Symlink resolves, env file exists, binary runs.

---

## Task 4: Install and start systemd user service

**Purpose:** Register `odin-os` as a systemd user service that starts on boot and restarts on failure.

**Files:**
- Create (homelab): `~/.config/systemd/user/odin-os.service`

**Acceptance Criteria:**
- [ ] Service file installed
- [ ] Service enabled and started
- [ ] Status shows `active (running)`

- [ ] **Step 1: Copy service file**

  Run on homelab:

  ```bash
  ssh homelab "mkdir -p ~/.config/systemd/user && cp ~/odin-os-live/deploy/systemd/odin-os.service ~/.config/systemd/user/"
  ```

- [ ] **Step 2: Enable and start**

  Run on homelab:

  ```bash
  ssh homelab "systemctl --user daemon-reload && systemctl --user enable --now odin-os.service"
  ```

- [ ] **Step 3: Verify status**

  Run on homelab:

  ```bash
  ssh homelab "systemctl --user status odin-os.service --no-pager"
  ```

  Expected: `active (running)`

---

## Task 5: Verify end-to-end

**Purpose:** Confirm the service is healthy, the router is active, and LLM matching works.

**Files:** None (verification only)

**Acceptance Criteria:**
- [ ] `odin doctor` reports healthy
- [ ] `odin do` returns a matched skill with confidence > 0
- [ ] No old orchestrator units visible

- [ ] **Step 1: Service health**

  Run on homelab:

  ```bash
  ssh homelab "cd ~/odin-os-live && export OPENROUTER_API_ENDPOINT=https://openrouter.ai/api/v1/chat/completions && export OPENROUTER_API_KEY=${OPENROUTER_API_KEY} && ./bin/odin doctor 2>&1 | head -10"
  ```

  Expected: `status=healthy` or `degraded` (registry diagnostics are expected), no critical failures.

- [ ] **Step 2: Router E2E**

  Run on homelab:

  ```bash
  ssh homelab "cd ~/odin-os-live && export OPENROUTER_API_ENDPOINT=https://openrouter.ai/api/v1/chat/completions && export OPENROUTER_API_KEY=${OPENROUTER_API_KEY} && ./bin/odin do 'plan the architecture for a new feature' 2>&1"
  ```

  Expected: `Matched skill: architecture-plan (confidence: ...)`

- [ ] **Step 3: Old units gone**

  Run on homelab:

  ```bash
  ssh homelab "systemctl list-units --type=service | grep odin"
  ```

  Expected: Only `odin-os.service`

---

## Final Verification

Run:

```bash
ssh homelab "systemctl --user is-active odin-os.service"
ssh homelab "cd ~/odin-os-live && ./bin/odin do 'plan the architecture' 2>&1 | grep -E 'Matched|No matching'"
```

Expected:

```text
active
Matched skill: architecture-plan
```

---

## Rollback Path

If the service fails to start:

1. `ssh homelab "systemctl --user stop odin-os.service"`
2. `ssh homelab "systemctl --user disable odin-os.service"`
3. `ssh homelab "rm ~/.config/systemd/user/odin-os.service"`
4. `ssh homelab "systemctl --user daemon-reload"`
5. The old orchestrator services are already removed; restoring them would require reinstalling the `odin-orchestrator` repo.
