# Odin OS Homelab Persistent Service Deployment

## Context

The `odin-orchestrator` project has been retired and removed from the homelab. All runtime responsibility now sits with `odin-os`. Currently `odin-os` only runs manually (CLI commands like `odin do`, `odin skills index`). To unlock background intake processing, scheduled jobs, and the skill router, `odin-os` must run as a persistent systemd user service.

## Goals

1. Remove all stale `odin-orchestrator` systemd units from the homelab.
2. Deploy `odin-os` as a systemd **user** service that starts on boot and restarts on failure.
3. Enable the skill router in the deployed config so intake items are auto-routed.
4. Verify the service is healthy and the router works end-to-end.

## Non-Goals

- Building a CI/release pipeline for binary distribution.
- Docker deployment on the homelab.
- Removing the `odin-orchestrator` source repo (already done).

## Design

### 1. Cleanup Old Orchestrator Services

The old orchestrator left several systemd system units in `/etc/systemd/system/`:

- `odin.service`
- `odin-engine.service`
- `odin-dropbox.service`
- `odin-keepalive.service` / `odin-keepalive.timer`
- `odin-post-maintenance.service`
- `odin-slack-gateway.service`
- `odin-worker-shim@.service` and instantiated units
- `odin-content-fetcher.service`

**Action:** Stop, disable, and remove these files. Run `systemctl daemon-reload` so systemd forgets them.

### 2. Worktree-as-Live Deployment

The canonical `odin-os` repo lives in a git worktree at:

```
/home/orchestrator/.config/superpowers/worktrees/odin-os/main-synced
```

Create a symlink so the systemd service can reference a stable path:

```bash
ln -s \
  /home/orchestrator/.config/superpowers/worktrees/odin-os/main-synced \
  ~/odin-os-live
```

The service file (`deploy/systemd/odin-os.service`) expects `ExecStart=%h/odin-os-live/bin/odin serve`.

**Future updates:** `cd` into the worktree, `git pull`, `go build -o bin/odin ./cmd/odin`. The symlink means the service automatically picks up the new binary on restart.

### 3. Config Changes

`config/odin.yaml` on `main` currently has:

```yaml
router:
  enabled: false
  model_key: gpt-5.4
```

Change to:

```yaml
router:
  enabled: true
  model_key: openrouter-kimi-k2-6
  high_confidence_threshold: 0.85
  medium_confidence_threshold: 0.60
  max_retries: 1
```

Rationale: The homelab is the primary runtime environment. Having the router off by default means intake items never get skill-matched unless an operator manually flips the flag. Committing `enabled: true` keeps deployed environments from drifting.

### 4. Environment File

Create `~/.config/odin/odin-os.env` from `deploy/systemd/odin-os.env.example`. Required populated values:

| Variable | Value |
|----------|-------|
| `ODIN_ROOT` | `/home/orchestrator/.local/state/odin-os` |
| `ODIN_HTTP_ADDR` | `127.0.0.1:9444` |
| `OPENROUTER_API_ENDPOINT` | `https://openrouter.ai/api/v1/chat/completions` |
| `OPENROUTER_API_KEY` | *(provided secret)* |
| `ODIN_ADMIN_TOKEN` | *(generated secret)* |

Optional but recommended:

| Variable | Purpose |
|----------|---------|
| `ODIN_EMAIL_ACTION_SENDMAIL_PATH` | `/usr/bin/msmtp` |
| `ODIN_EMAIL_ACTION_RECIPIENT` | `marcusgoll@gmail.com` |

### 5. Systemd User Service Install

Copy the user unit into place:

```bash
mkdir -p ~/.config/systemd/user
cp deploy/systemd/odin-os.service ~/.config/systemd/user/
systemctl --user daemon-reload
systemctl --user enable --now odin-os.service
```

The unit runs as the `orchestrator` user, restarts on failure, and has sandboxing (`ProtectSystem=full`, `PrivateTmp=true`, etc.).

### 6. Verification

| Check | Command | Expected |
|-------|---------|----------|
| Service status | `systemctl --user status odin-os` | `active (running)` |
| Health | `curl -s http://127.0.0.1:9444/health` or `odin healthcheck` | `healthy` |
| Doctor | `odin doctor` | No critical failures |
| Router E2E | `odin do "plan the architecture"` | Matched skill with confidence |
| Old units gone | `systemctl list-units --type=service \| grep odin` | Only `odin-os.service` |

## Risks

- **Worktree drift:** Running `git checkout` or `git reset` in the worktree while the service is active could briefly break the binary. Mitigation: the service restarts on failure (`Restart=on-failure`), and updates should be done during low-activity windows.
- **API cost:** Enabling the router by default means every actionable intake item triggers an LLM call. Mitigation: the feature already has confidence thresholds; low-confidence matches fall through without cost. Monitor OpenRouter usage.
- **Config on `main`:** Committing `router.enabled: true` affects all clones. For dev machines this is harmless (no intake items = no LLM calls), but it changes the default behavior.

## Future Work

- Build a `make install-homelab` target that automates symlink + service + env file creation.
- Add a release script that builds a standalone binary archive (no Go toolchain needed on the homelab).
- Migrate from user unit to system unit if multi-user access or privileged ports are needed.
