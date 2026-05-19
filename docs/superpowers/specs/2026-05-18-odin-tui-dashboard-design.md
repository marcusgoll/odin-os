# Odin TUI Dashboard Design

## Purpose

Replace the current telemetry-only `odin tui` with a dense, colorful, read-only dashboard that renders the rich `overview.View` data already produced by `odin overview`. The dashboard fills the entire terminal, locks section heights to prevent scrolling, and gracefully collapses lower-priority sections when vertical space is tight.

## Background

The current `odin tui` (`internal/cli/tui/`) fetches Prometheus/Loki telemetry and renders three boxed sections: ODIN OBSERVABILITY, ACTION REQUIRED, and RECENT LOGS. It is hardcoded to 76 columns and does not use the rich operational data available in the SQLite store.

The `odin overview` command (`internal/cli/overview/` + `internal/cli/render/`) produces a comprehensive `overview.View` with ~20 lanes of data, but its text renderer is a dense keyword-value dump without visual hierarchy.

This design merges the two: the TUI becomes a real-time dashboard for `overview.View`.

## Goals

- Show `overview.View` data in sections and tables.
- Merge Intake Inbox data into a single **Recent Work** section; no standalone Inbox/Outbox panel.
- Responsive to terminal width and height.
- Dense: fill the whole terminal with minimal padding.
- Lock section heights: no scrolling required.
- Colorful: status badges, zebra-striped tables, adaptive colors.
- Reuse existing `overview.Service` and `overview.View` without new data abstractions.

## Non-Goals

- Interactive TUI (keyboard navigation, mouse clicks, selection). This is read-only.
- Customizing section order or visibility via flags or config files.
- Replacing `odin overview --json` or its text renderer.

## Architecture

### Packages

```
internal/cli/tui/
  client.go          # Existing; modified to support overview data path
  model.go           # Existing; extended with overview.View
  render.go          # Existing boxed renderer; deprecated, kept for fallback
  dashboard.go       # NEW: Lipgloss layout engine + section renderers
  dashboard_test.go  # NEW: unit tests for layout engine and sections
```

### Data Flow

```
[odin tui]
   |
   v
[lifecycle/run.go] --case "tui"--> runTUIWithApp(ctx, app, args, stdout)
   |
   v
[tui.RunWithApp] --> overview.Service{Store: app.Store, ...}.Build(ctx, scope)
   |
   v
[overview.View] --> dashboard.Render(view, width, height) --> string
   |
   v
[stdout] (clear screen + write)
```

The lifecycle runner already has `bootstrap.App` when dispatching the `tui` subcommand. Today it calls `runTUI(ctx, args[1:], stdout)` which discards `app`. We change this path to pass `app` into the TUI so it can call `overview.Service` directly.

A lightweight Prometheus health ping is still performed so the header can display telemetry freshness (`fresh` / `stale`). The main body of the dashboard comes from `overview.View`.

### Terminal Size Detection

Before each frame render, query terminal dimensions via `golang.org/x/term.GetSize` on `stdout`. If `stdout` is not a terminal (e.g., piped), fall back to `width=120, height=40` or the dimensions implied by the `COLUMNS`/`LINES` environment variables.

## Layout Engine

### Section Definition

Each section is defined by:

| Field | Description |
|-------|-------------|
| `name` | Section title |
| `priority` | Lower = more important, less likely to collapse |
| `minHeight` | Lines required when fully collapsed (typically 1) |
| `maxHeight` | Lines desired when fully expanded |
| `render(width, height)` | Returns rendered string for given dimensions |

### Algorithm

```
func layout(sections []Section, width, height int) string:
    spacing = 1  // blank line between sections
    totalMin = sum(section.minHeight) + (len(sections)-1)*spacing

    if totalMin > height:
        // Collapse lowest-priority sections until we fit
        sort sections by priority descending
        for each section:
            if totalMin <= height: break
            reduce section to minHeight (or hide if minHeight==0)
            recalculate totalMin
        sort sections by priority ascending

    surplus = height - totalMin
    // Distribute surplus: table sections get space first, then list sections
    tableSections = [Work Items, Initiatives, Companions]
    for each table section in priority order:
        give min(surplus, section.maxHeight - section.minHeight)
        subtract from surplus
    for each remaining section in priority order:
        give min(surplus, section.maxHeight - section.minHeight)
        subtract from surplus
    // Any remaining surplus stays unused (bottom margin)

    for each section:
        allocated = section.minHeight + bonus
        lines = section.render(width, allocated)
    join with spacing lines
```

### Priority Order

| Priority | Section | Min | Max | Notes |
|----------|---------|-----|-----|-------|
| 0 | Header | 1 | 1 | Always 1 line |
| 1 | Attention | 1 | 5 | Shows top 3 action items when expanded |
| 2 | Active Execution | 1 | 5 | Table of runs + swarms |
| 3 | Recent Work | 1 | 8 | Chronological feed |
| 4 | Work Items | 1 | 10 | Table; receives surplus space first |
| 5 | Initiatives | 1 | 6 | Table |
| 6 | Companions | 1 | 6 | Table |
| 7 | Review Queue | 1 | 3 | Summary counts by category |
| 8 | System | 1 | 3 | Catalog, memory, triggers, notifications |

## Sections

### Header

Single line. Format:

```
ODIN · workspace:{key} · {health} · telemetry: {freshness}
```

- `health`: `ready` / `not_ready` / `degraded` / `unknown`
- `freshness`: `fresh` / `stale`
- Colors: bold cyan/blue, with red highlight if health is degraded/unknown.

### Attention

Collapsed (1 line):
```
Attention: 3 approvals, 1 incident, 2 blocked, 1 failed
```

Expanded (up to 5 lines): list of top action items with color-coded badges:
- `APPROVAL` / `BLOCKED` / `FAILED` / `INCIDENT` / `RECOVERY`
- Sorted by severity: failed/incident first, then approvals, then blocked, then recoveries.
- Each line: badge + short description + relative timestamp.

### Active Execution

Collapsed (1 line):
```
Active: 2 runs, 1 swarm
```

Expanded (up to 5 lines): table with columns `Run`, `Work Item`, `Project`, `Companion`, `Executor`, `Status`.
- Swarms are rendered as pseudo-runs with `swarm={key}` in the Run column.
- Status cells use background-color badges.

### Recent Work

Collapsed (1 line):
```
Recent: 5 events (2 skills, 1 intake, 2 activity)
```

Expanded (up to 8 lines): chronological feed merging:
- `Observability.ActivityLog` items
- `SkillActivity.Recent` items
- `IntakeInbox.Items` (raw items and linked evidence)

Merge algorithm: combine all three sources into a unified slice, sort by `OccurredAt` / `CreatedAt` descending, then render the top N items that fit the allocated height. Each line shows: relative timestamp + one-line summary + tag badge (`skill`, `intake`, `activity`). Truncated to fit width.

### Work Items

Collapsed (1 line):
```
Work Items: 8 open (2 blocked, 1 failed, 5 ready)
```

Expanded: table with columns `Key`, `Title`, `Status`, `Companion`, `Run`.
- Only non-closed work items.
- Sorted by status severity (failed → blocked → running → open).
- Status and Run columns use color badges.
- Title truncated with ellipsis.

### Initiatives

Collapsed (1 line):
```
Initiatives: 3 active (5 open work items, 2 runs)
```

Expanded: table with columns `Key`, `Title`, `Status`, `Owner`, `Open`, `Runs`, `Appr`.
- Sorted by open work item count descending.

### Companions

Collapsed (1 line):
```
Companions: 2 active (6 open work items, 3 runs, 1 blocked)
```

Expanded: table with columns `Key`, `Title`, `Kind`, `Open`, `Runs`, `Blocked`.

### Review Queue

Collapsed (1 line):
```
Review Queue: 12 total (3 intake, 2 goals, 4 approvals, 3 skills)
```

Expanded (up to 3 lines): small summary table by category.

### System

Collapsed (1 line):
```
System: 12 skills, 4 workflows, 8 tools · 42 memories · 3 triggers · 2 unread
```

Expanded (up to 3 lines): multi-line summary of capability catalog, memory, triggers, notifications, binary source.

## Color Scheme

Using `lipgloss.AdaptiveColor` for light/dark terminal compatibility.

| Element | Dark | Light |
|---------|------|-------|
| Header text | `#58a6ff` (blue) | `#0969da` |
| Section title | `#f0883e` (orange) | `#bc4c00` |
| Table header | `#58a6ff` | `#0969da` |
| Table zebra even | `#161b22` | `#f6f8fa` |
| Badge RUNNING/OPEN | `#238636` (green) | `#1a7f37` |
| Badge BLOCKED/PENDING | `#9e8c00` (yellow) | `#7d4e00` |
| Badge FAILED/INCIDENT | `#da3633` (red) | `#cf222e` |
| Badge UNKNOWN/STALE | `#484f58` (gray) | `#6e7781` |
| Dim text | `#8b949e` | `#656d76` |
| Border | `#30363d` | `#d0d7de` |

All padding is `0` vertical, `1` horizontal for maximum density.

## Error Handling

- **Store unavailable**: Render a single centered error box: "Odin store unavailable. Is `odin serve` running?" with red styling.
- **Telemetry unreachable**: Header shows `telemetry: stale` in gray/red. The rest of the dashboard still renders from the store.
- **Empty sections**: Render the section title + "none" in dim text. Do not hide empty sections (preserves layout stability).
- **Terminal size query fails**: Fallback to 120x40 or env vars. If all fail, render once and exit with a warning.

## Dependencies

Add one new direct dependency:

```
github.com/charmbracelet/lipgloss v0.12.0 (or latest v1.x)
```

`lipgloss` depends on `github.com/charmbracelet/x/ansi` and `github.com/muesli/termenv`. `termenv` depends on `github.com/mattn/go-isatty` which is already an indirect dependency in `go.mod`.

No Bubble Tea, no Bubbles, no tview.

## Testing Strategy

1. **Layout engine tests** (`dashboard_test.go`):
   - Given a set of fake sections and a terminal size, assert correct height allocation.
   - Assert collapse behavior when totalMin > height.
   - Assert surplus distribution logic.

2. **Section renderer tests**:
   - Render each section with a fake `overview.View` and assert output contains expected strings.
   - Assert truncation behavior at small widths.
   - Assert color/style presence via ANSI sequence inspection (or via `lipgloss.Style` getters if testing internals).

3. **Integration test**:
   - Run `odin tui --once` against a test database and verify the output contains expected section titles.

## Migration Path

1. Keep `render.go` (old boxed renderer) intact. Rename `RenderOverview` to `RenderOverviewLegacy`.
2. Build `dashboard.go` alongside it.
3. In `client.go`, add a flag `--legacy` to `odin tui` that uses the old renderer. Default to the new dashboard.
4. After the new dashboard is proven, remove the legacy renderer in a follow-up change.

## Remaining Risks

- **Wide Unicode characters** in work item titles or companion names may misalign table columns. Mitigation: use `lipgloss` which handles rune widths, or add `github.com/mattn/go-runewidth` if needed.
- **Very narrow terminals** (< 60 columns) may make tables unreadable even with truncation. Mitigation: on width < 60, collapse all tables to summary lines.
- **Performance**: `overview.Service.Build()` can be slow (many SQL queries). Rendering every 5 seconds may load the store. Mitigation: keep the default refresh interval at 5s; if profiling shows load, add caching inside the TUI client layer.
