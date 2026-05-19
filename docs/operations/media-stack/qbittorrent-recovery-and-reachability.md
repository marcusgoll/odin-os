# qBittorrent Recovery And Reachability

This playbook records the accepted operating boundary for qBittorrent recovery and torrent reachability on the homelab media stack.

The live recovery monitor is currently operator-owned runtime state, not an Odin-controlled action path:

- script: `/home/orchestrator/.homelab-runtime/qbittorrent-health/check-qbittorrent.sh`
- service: `/home/orchestrator/.config/systemd/user/qbittorrent-health.service`
- timer: `/home/orchestrator/.config/systemd/user/qbittorrent-health.timer`
- runtime decision log: `/home/orchestrator/.homelab-runtime/qbittorrent-health/README.md`

This stays in `.homelab-runtime` until a source-controlled homelab config owner exists for both `/opt/docker/media-stack` and runtime overlays. Odin may document and observe this path, but must not create a parallel qBittorrent recovery mechanism.

## Trigger

- qBittorrent Web API is unavailable.
- The qBittorrent container is wedged or Docker/containerd reports a stale task state.
- Torrent connectivity is degraded despite qBittorrent reporting a connected state.
- Many torrents have zero or partial availability.

## Evidence

Collect read-only evidence first:

```bash
systemctl --user list-timers --all qbittorrent-health.timer --no-pager
journalctl --user -u qbittorrent-health.service --since '15 minutes ago' --no-pager
/home/orchestrator/.homelab-runtime/qbittorrent-health/check-qbittorrent.sh
docker exec qbittorrent sh -lc 'curl -fsS http://127.0.0.1:8081/api/v2/sync/maindata | jq .server_state'
docker exec gluetun sh -lc 'wget -qO- https://ipinfo.io/ip || true'
```

Reachability staging artifacts live under:

```bash
/home/orchestrator/.homelab-runtime/media-stack-reachability/
```

Read-only helpers:

```bash
/home/orchestrator/.homelab-runtime/media-stack-reachability/airvpn-qbit-port-preflight.sh [forwarded-port]
/home/orchestrator/.homelab-runtime/media-stack-reachability/verify-qbit-reachability.sh <forwarded-port>
/home/orchestrator/.homelab-runtime/media-stack-reachability/refresh-arr-replacement-staging.sh
/home/orchestrator/.homelab-runtime/media-stack-reachability/preview-arr-replacements.sh --max 10
```

## Safe Actions

- Keep the `qbittorrent-health.timer` enabled and active.
- Run the health script manually to confirm the API path and recovery behavior.
- Inspect qBittorrent DHT, peer counts, listen port, torrent count, and availability.
- Preflight a proposed AirVPN port without mutating Gluetun or qBittorrent:

  ```bash
  /home/orchestrator/.homelab-runtime/media-stack-reachability/airvpn-qbit-port-preflight.sh <forwarded-port>
  /home/orchestrator/.homelab-runtime/media-stack-reachability/apply-airvpn-qbit-port.sh --check <forwarded-port>
  ```

- Refresh the zero-availability replacement staging from live qBittorrent plus
  live Radarr/Sonarr queue records:

  ```bash
  /home/orchestrator/.homelab-runtime/media-stack-reachability/refresh-arr-replacement-staging.sh
  ```

- Preview the exact Arr queue records a small replacement batch would touch.
  The preview includes whether each displayed queue ID is present in the live
  Arr queue snapshot:

  ```bash
  /home/orchestrator/.homelab-runtime/media-stack-reachability/preview-arr-replacements.sh --max 10
  ```

- Dry-run Arr replacement planning:

  ```bash
  /home/orchestrator/.homelab-runtime/media-stack-reachability/replace-zero-availability-via-arr.sh --dry-run
  ```

- Check a bounded Arr replacement batch against the live queue snapshot without
  deleting anything:

  ```bash
  /home/orchestrator/.homelab-runtime/media-stack-reachability/replace-zero-availability-via-arr.sh --check --max 10
  ```

## Approval-Required Actions

- Restarting or recreating qBittorrent outside the existing health monitor.
- Applying an AirVPN forwarded port to Gluetun and qBittorrent:

  ```bash
  /home/orchestrator/.homelab-runtime/media-stack-reachability/apply-airvpn-qbit-port.sh <forwarded-port> --confirm apply-airvpn-qbit-port
  ```

  For the current custom AirVPN OpenVPN setup, the approved port is applied as
  Gluetun `FIREWALL_VPN_INPUT_PORTS` plus qBittorrent's listen port. Gluetun's
  automatic `VPN_PORT_FORWARDING_LISTENING_PORT` may remain `0` because the
  port is reserved in the AirVPN account and supplied by the operator. The
  apply helper backs up qBittorrent preferences before mutation and refuses an
  unexpected non-AirVPN/custom-OpenVPN Gluetun configuration.

- Removing Arr queue items, blocklisting dead releases, and searching for replacements:

  ```bash
  /home/orchestrator/.homelab-runtime/media-stack-reachability/replace-zero-availability-via-arr.sh --apply --max 10 --confirm replace-zero-availability-via-arr
  ```

Apply mode validates the selected queue IDs against the live Arr queue snapshot
before deleting anything. It is destructive to downloader queue state and must
stay operator-approved.
After a successful approved batch it records:

- `/home/orchestrator/.homelab-runtime/media-stack-reachability/arr-replacement-applied-<timestamp>.jsonl`
- `/home/orchestrator/.homelab-runtime/media-stack-reachability/arr-replacement-applied.ok`

After an approved AirVPN port-forward apply, verify the live result:

```bash
/home/orchestrator/.homelab-runtime/media-stack-reachability/verify-qbit-reachability.sh <forwarded-port>
```

The verifier checks qBittorrent's configured listen port, Gluetun's firewall input port, DHT and peer state, VPN external IP, and a best-effort TCP probe. A true outside-network port checker is still stronger proof for incoming reachability.

## Forbidden Actions

- Do not open qBittorrent's default `6881` port blindly.
- Do not enable Gluetun port forwarding without an AirVPN account-reserved forwarded port.
- Do not delete payload files, persistent volumes, or media library files as part of replacement.
- Do not rotate VPN, Arr, or qBittorrent credentials from this playbook.

## Rollback Trigger

- Gluetun loses VPN connectivity after a port-forward change.
- qBittorrent reports disconnected, zero DHT nodes, or a listen port different from the reserved forwarded port.
- Arr replacement removes the wrong queue records or creates unexpected search churn.

Rollback is the prior compose/runtime configuration plus qBittorrent listen-port settings. Preserve the generated override and command output before reverting so the failed change remains inspectable.

## Closeout

Close the incident only when:

- `qbittorrent-health.timer` is active and recent logs show API success.
- qBittorrent reports `connection_status=connected`.
- DHT and peer counts are nonzero.
- the configured listen port matches the AirVPN forwarded port, if port forwarding was applied.
- `verify-qbit-reachability.sh <forwarded-port>` passes, if port forwarding was applied.
- zero-availability replacement actions are either explicitly applied in an approved batch or left staged with a current dry-run summary.
- any approved Arr replacement batch was refreshed and previewed immediately
  before approval, with displayed queue records present in the live Arr queue
  snapshot.
- the active-goal closeout runner passes after any approved cron, AirVPN, and
  Arr actions:

  ```bash
  /home/orchestrator/.homelab-runtime/goal-audits/run-memory-qbit-odin-closeout.sh
  ```

  The runner refreshes the completion audit, runs the unified verifier, and
  prints the current operator unblock packet if any gate still fails.
