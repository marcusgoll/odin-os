# Comments/Blockers Pagination & E2E Proof — Design Spec

**Date:** 2026-05-20  
**Status:** Approved  
**Depends on:** `docs/superpowers/specs/2026-05-19-agents-as-teammates-design.md`

---

## 1. Overview & Goal

Add pagination to `odin task comments` and `odin task blockers` to prevent unbounded output on high-volume tasks. Add an E2E test that exercises the full CLI flow against a real workspace to close the live-verification gap.

---

## 2. Data Model

No schema changes. Existing `task_comments` and `task_blockers` tables support `LIMIT` and `OFFSET`.

---

## 3. Store Layer

Add `Limit` and `Offset` to existing param structs:

```go
type ListTaskCommentsParams struct {
    TaskID int64
    Limit  int
    Offset int
}

type ListTaskBlockersParams struct {
    TaskID int64
    Limit  int
    Offset int
}
```

Update SQL in `store.go`:

```sql
SELECT id, task_id, author_companion_id, body, created_at
FROM task_comments
WHERE task_id = ?
ORDER BY created_at ASC, id ASC
LIMIT ? OFFSET ?
```

```sql
SELECT id, task_id, author_companion_id, summary, details, status, created_at, resolved_at, resolved_by_companion_id
FROM task_blockers
WHERE task_id = ?
LIMIT ? OFFSET ?
```

If `Limit` is 0, use a default of 50. If `Offset` is 0, omit the offset clause or pass 0.

---

## 4. Services

Update `comments.Service.ListComments` and `blockers.Service.ListBlockers` signatures to accept limit/offset, or update their internal params structs.

Default behavior: `limit=50`, `offset=0` when not specified by caller.

---

## 5. CLI Surface

Update `internal/cli/commands/task.go`:

```
odin task comments --project <key> --task <key> [--limit N] [--offset N]
odin task blockers --project <key> --task <key> [--limit N] [--offset N]
```

- `--limit` defaults to 50, max 500.
- `--offset` defaults to 0.

Update `TaskCommand` struct with `Limit` and `Offset` fields.

---

## 6. E2E Test

Create `internal/e2e/agents_as_teammates_test.go` (or add to existing e2e suite):

1. Bootstrap workspace, project, companion, task via store/helpers.
2. Run `odin companion comment --project <key> --task <key> --text "Hello"`
3. Run `odin companion block --project <key> --task <key> --summary "Blocked"`
4. Run `odin task comments --project <key> --task <key>` and assert body contains "Hello".
5. Run `odin task blockers --project <key> --task <key>` and assert summary contains "Blocked".
6. Run `odin overview --json` and assert `comment_count == 1` and `open_blocker_count == 1`.
7. Test pagination: add 55 comments, run with `--limit 50`, assert 50 returned; run with `--offset 50`, assert 5 returned.

Use `odin-os/internal/e2e` patterns (exec `cmd/odin`, capture JSON output).

---

## 7. Error Handling

| Scenario | Behavior |
|----------|----------|
| Negative limit | Clamp to 1 |
| Limit > 500 | Clamp to 500 |
| Negative offset | Clamp to 0 |
| Offset beyond row count | Return empty slice |

---

## 8. Testing Strategy

| Layer | Tests |
|-------|-------|
| Store | Update `TestAgentsAsTeammates_CRUD` to assert LIMIT/OFFSET behavior |
| Service | Update service tests to verify default limit/offset |
| CLI parser | Add `TestParseTask_CommentsLimitOffset` |
| E2E | New `TestAgentsAsTeammates_EndToEnd` |

---

## 9. Out of Scope

- Delete/archive for comments/blockers
- Real-time updates
- Rate-limiting
- Web UI pagination

---

## 10. Migration

None required.
