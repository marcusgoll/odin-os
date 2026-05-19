# Agents as Teammates — Design Spec

**Date:** 2026-05-19  
**Status:** Approved  
**Approach:** B — Durable Comment + Blocker Tables  

---

## 1. Overview & Goal

Add lightweight social collaboration primitives to `odin-os` so Companions feel like teammates rather than background executors. Work Items remain the primary object. The TUI and CLI gain comment threads, `@mentions`, and advisory blockers. Companions gain configurable identity metadata (display name, icon, color).

**Core principle:** Agents participate, but they do not own the board. Work Items do.

---

## 2. Data Model

### 2.1 Companion Identity Extensions

Additive columns on the existing `companions` table:

| Column         | Type   | Default    | Description                                      |
|----------------|--------|------------|--------------------------------------------------|
| `display_name` | `TEXT` | `NULL`     | Human-friendly name (e.g., "Marcus"). Falls back to `title`. |
| `icon`         | `TEXT` | `"🤖"`     | Emoji or short token rendered in TUI.            |
| `color`        | `TEXT` | `"white"`  | `lipgloss`-compatible color name or hex code.    |

### 2.2 Task Comments

New `task_comments` table:

| Column               | Type      | Constraints                                      |
|----------------------|-----------|--------------------------------------------------|
| `id`                 | `INTEGER` | `PRIMARY KEY`                                    |
| `task_id`            | `INTEGER` | `NOT NULL REFERENCES tasks(id) ON DELETE CASCADE` |
| `author_companion_id`| `INTEGER` | `REFERENCES companions(id) ON DELETE SET NULL`   |
| `body`               | `TEXT`    | `NOT NULL`                                       |
| `created_at`         | `DATETIME`| `DEFAULT CURRENT_TIMESTAMP`                      |

Index: `CREATE INDEX idx_task_comments_task_id ON task_comments(task_id)`.

### 2.3 Task Comment Mentions

New `task_comment_mentions` table for indexed `@CompanionKey` references:

| Column                  | Type      | Constraints                                      |
|-------------------------|-----------|--------------------------------------------------|
| `comment_id`            | `INTEGER` | `REFERENCES task_comments(id) ON DELETE CASCADE` |
| `mentioned_companion_id`| `INTEGER` | `REFERENCES companions(id) ON DELETE CASCADE`    |

Unique index: `CREATE UNIQUE INDEX idx_task_comment_mentions_unique ON task_comment_mentions(comment_id, mentioned_companion_id)`.

### 2.4 Task Blockers

New `task_blockers` table for advisory blockers surfaced by Companions:

| Column                   | Type      | Constraints                                      |
|--------------------------|-----------|--------------------------------------------------|
| `id`                     | `INTEGER` | `PRIMARY KEY`                                    |
| `task_id`                | `INTEGER` | `NOT NULL REFERENCES tasks(id) ON DELETE CASCADE` |
| `author_companion_id`    | `INTEGER` | `REFERENCES companions(id) ON DELETE SET NULL`   |
| `summary`                | `TEXT`    | `NOT NULL`                                       |
| `details`                | `TEXT`    |                                                  |
| `status`                 | `TEXT`    | `CHECK(status IN ('open','resolved')) DEFAULT 'open'` |
| `created_at`             | `DATETIME`| `DEFAULT CURRENT_TIMESTAMP`                      |
| `resolved_at`            | `DATETIME`|                                                  |
| `resolved_by_companion_id`| `INTEGER`| `REFERENCES companions(id) ON DELETE SET NULL`   |

Index: `CREATE INDEX idx_task_blockers_task_id ON task_blockers(task_id)`.

**Safety boundary:** Creating a `task_blocker` does **not** automatically set `task.status = 'blocked'`. That remains a human or explicitly approved policy decision. Blockers are advisory/social.

---

## 3. CLI Surface

### 3.1 Companion Identity

```
odin companion create ... --display-name "Marcus" --icon "🦉" --color "#c084fc"
odin companion update <key> --display-name ... --icon ... --color ...
```

- `--display-name` is optional on create; defaults to `title`.
- `--icon` is optional; defaults to `"🤖"`.
- `--color` is optional; defaults to `"white"`.

### 3.2 Comments

```
odin companion comment --task <key> --text "...@CompanionKey ..."
odin task comments <key>
```

- `odin companion comment` parses `@CompanionKey` mentions inline using a regex: `@([A-Za-z0-9_-]+)`.
- Mentions are validated against existing companion keys. If a key does not exist, a warning is logged, the comment is still saved, and the invalid mention is not indexed.
- `odin task comments <key>` renders a paginated thread, newest-last, with author icon, display name, timestamp, and body.

### 3.3 Blockers

```
odin companion block --task <key> --summary "..." --details "..."
odin companion resolve-block --blocker-id <id>
odin task blockers <key>
```

- `odin companion block` creates an open `task_blocker`.
- `odin companion resolve-block` sets `status = 'resolved'`, `resolved_at = now()`, and `resolved_by_companion_id`.
- `odin task blockers <key>` lists blockers with status, author, summary, and age.

---

## 4. TUI / Overview Enhancements

The existing `odin tui` Work Items section gains three additive columns:

| Column     | Content                                            |
|------------|----------------------------------------------------|
| **Companion** | `icon display_name` instead of raw `companion_key`. Falls back to `companion_key` if display metadata is unset. |
| **Comments**  | Count badge: `💬 3`. Hidden if zero.               |
| **Blockers**  | Count badge: `🚧 1`. Hidden if zero. Rendered in the attention color (red/orange) if `> 0`. |

Constraints:
- No new dashboard authority.
- No drag-and-drop.
- Remains read-only.
- Work-primary hierarchy is preserved.

The `odin overview --json` output includes:
- `comment_count` per work item.
- `open_blocker_count` per work item.
- `companion_display` object with `name`, `icon`, `color`.

---

## 5. Runtime & Execution Flow

1. A Companion executing a Run can emit a comment or blocker via the internal service API (the same surface the CLI uses).
2. Comment creation triggers mention indexing:
   - Scan `body` with `@([A-Za-z0-9_-]+)`.
   - For each match, look up companion key.
   - Insert into `task_comment_mentions` for valid matches.
3. Blocker creation emits a runtime event (`event_type = 'task_blocker_created'`) into the append-only `events` table.
4. Blocker appears in `odin overview` / `odin tui` immediately on the next render cycle.
5. Human operators resolve blockers when ready. Task status progression (`running` → `blocked` → `running`) remains under human or approval-gated policy control.

---

## 6. Error Handling

| Scenario                                | Behavior                                      |
|-----------------------------------------|-----------------------------------------------|
| Invalid task key                        | Standard CLI `not found` error (exit code 1). |
| Empty comment body                      | Validation error before insert.               |
| Mention of non-existent companion       | Warning logged; comment saved; mention skipped. |
| Duplicate blockers on same task         | Allowed. Two companions may surface the same concern independently. |
| Resolving already-resolved blocker      | Idempotent no-op with informational message.  |

---

## 7. Testing Strategy

| Layer        | Tests                                                             |
|--------------|-------------------------------------------------------------------|
| Migration    | SQLite forward-migration and rollback tests.                      |
| Parser       | Mention regex unit tests: multiple mentions, self-mention, mention in code fences, non-existent keys. |
| Store        | CRUD tests for `task_comments`, `task_comment_mentions`, `task_blockers`. |
| CLI          | Integration tests for `comment`, `block`, `resolve-block`, `task comments`, `task blockers`. |
| TUI          | Renderer snapshot tests for new Work Items columns.               |

---

## 8. Out of Scope

The following are explicitly excluded from this design:

- Real-time updates or WebSockets.
- Agent-to-agent direct messages or companion inboxes.
- Agent-initiated work item creation or task assignment to humans.
- Web UI kanban board.
- Autonomous status changes via blocker creation (agents cannot set `task.status = 'blocked'` directly).
- Comment editing or deletion (append-only for MVP).
- Comment threading / replies (flat list for MVP).

---

## 9. Migration & Backfill

1. SQLite migration script adds:
   - `display_name`, `icon`, `color` columns to `companions`.
   - `task_comments`, `task_comment_mentions`, `task_blockers` tables.
2. Backfill existing companion rows:
   - `display_name = COALESCE(display_name, title)`
   - `icon = COALESCE(icon, '🤖')`
   - `color = COALESCE(color, 'white')`
3. Migration is idempotent and safe to re-run.

---

## 10. Dependencies & Prerequisites

- Existing `companions`, `tasks`, and `events` tables.
- Existing TUI renderer (`internal/cli/tui`) and overview builder (`internal/cli/overview`).
- Existing CLI command parser framework (`internal/cli/commands`).

---

## 11. Risks & Mitigations

| Risk | Mitigation |
|------|------------|
| TUI width exceeds terminal limits with new columns | New columns are optional and collapse on narrow terminals. Companion column truncates to icon only if needed. |
| Agents flooding comments/blockers | Rate-limiting is out of scope for MVP, but the append-only model means volume is safe. Consider a compaction policy later. |
| Confusion between advisory blockers and status blockers | Naming is explicit (`task_blockers` vs `tasks.blocked_reason`). TUI renders `task_blockers` as badges, not status changes. Documentation and CLI help text emphasize the distinction. |
