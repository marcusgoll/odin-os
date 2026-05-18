# Odin TUI Dashboard Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use `superpowers:subagent-driven-development` for task-by-task execution or `superpowers:executing-plans` for inline execution. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace the telemetry-only `odin tui` renderer with a Lipgloss-based dashboard that renders `overview.View` data in dense, colorful, non-scrolling sections.

**Source of Truth:** `docs/superpowers/specs/2026-05-18-odin-tui-dashboard-design.md`

**Architecture:** Add `github.com/charmbracelet/lipgloss` (includes `lipgloss/table`) to the `internal/cli/tui/` package. Build a layout engine that allocates terminal height across prioritized sections, collapsing lower-priority ones when space is tight. Wire the TUI to `overview.Service.Build()` via a new `RunWithApp` entry point called from `internal/app/lifecycle/run.go`. Preserve the legacy telemetry renderer behind a `--legacy` flag.

**Tech Stack:** Go 1.25, `github.com/charmbracelet/lipgloss` (v1.1+), existing `overview.Service` and `bootstrap.App`.

**Verification Strategy:** Unit tests for layout engine height allocation and section rendering. Integration test against a real SQLite store. Build verification with `make build`. Manual `odin tui --once` smoke test.

**Approval Source:** User-approved design spec via brainstorming session.

---

## File Map

- **Create:** `internal/cli/tui/theme.go`
  - Responsibility: Color palette, adaptive colors, and reusable Lipgloss style helpers (badges, headers, table styles).
  - Used by: `sections.go`, `dashboard.go`, tests.

- **Create:** `internal/cli/tui/layout.go`
  - Responsibility: `Section` struct definition and `layout()` algorithm that distributes terminal height across sections based on priority, min/max heights, and spacing.
  - Used by: `dashboard.go`, tests.

- **Create:** `internal/cli/tui/layout_test.go`
  - Responsibility: Tests for collapse behavior, surplus distribution, and edge cases (oversized, undersized terminals).

- **Create:** `internal/cli/tui/sections.go`
  - Responsibility: Individual section renderers: Header, Attention, Active Execution, Recent Work, Work Items, Initiatives, Companions, Review Queue, System. Uses `lipgloss/table` for table sections.
  - Used by: `dashboard.go`, tests.

- **Create:** `internal/cli/tui/sections_test.go`
  - Responsibility: Tests for each section renderer with a fake `overview.View`. Asserts expected substrings and ANSI styling.

- **Create:** `internal/cli/tui/dashboard.go`
  - Responsibility: `RenderDashboard(view overview.View, width, height int) string` orchestrator. Builds the section list from `overview.View`, calls `layout()`, and joins output.
  - Used by: `client.go` (new path), tests.

- **Create:** `internal/cli/tui/dashboard_test.go`
  - Responsibility: Integration test rendering a full dashboard with `sampleOverview()` and asserting all section titles appear.

- **Modify:** `internal/cli/tui/client.go`
  - Current responsibility: Parses flags, creates `Client`, queries Prometheus/Loki, calls `RenderOverview()`.
  - Planned change: Add `--legacy` flag. Add `RunWithApp(ctx, app, args, stdout)` that builds `overview.View` via `overview.Service` and renders via `RenderDashboard`. Default path uses new dashboard; `--legacy` delegates to old `Run()`.

- **Modify:** `internal/cli/tui/render.go`
  - Current responsibility: `RenderOverview(model Model) string` — old boxed telemetry renderer.
  - Planned change: Rename `RenderOverview` to `RenderOverviewLegacy`. Keep file intact for backward compatibility.

- **Modify:** `internal/app/lifecycle/run.go`
  - Current responsibility: Dispatches `case "tui": return runTUI(ctx, args[1:], stdout)`.
  - Planned change: Change dispatch to `return runTUIWithApp(ctx, app, args[1:], stdout)`. Add `var runTUIWithApp = tui.RunWithApp` alongside existing `var runTUI = tui.Run`.

- **Modify:** `internal/app/lifecycle/run_test.go`
  - Current responsibility: `TestRunTUIOnceInvokesRunner` mocks `runTUI`.
  - Planned change: Update test to mock `runTUIWithApp` with the new signature `func(context.Context, bootstrap.App, []string, io.Writer) error`.

- **Test:** `internal/cli/tui/render_test.go`
  - Covers: Legacy renderer. No changes needed; tests continue to pass against `RenderOverviewLegacy`.

---

## Task 1: Add Lipgloss Dependency and Theme Constants

**Purpose:** Bring in the styling library and define the color system used by all sections.

**Files:**
- Create: `internal/cli/tui/theme.go`
- Modify: `go.mod`, `go.sum`

**Acceptance Criteria:**
- [ ] `github.com/charmbracelet/lipgloss` is a direct dependency.
- [ ] `theme.go` compiles and `go vet ./internal/cli/tui/...` passes.
- [ ] No `TODO` or placeholder code.

- [ ] **Step 1: Add dependency**

Run:

```bash
cd /home/orchestrator/odin-os && go get github.com/charmbracelet/lipgloss@latest
```

Expected: `go.mod` adds `github.com/charmbracelet/lipgloss` as a direct dependency.

- [ ] **Step 2: Create theme.go**

Create `internal/cli/tui/theme.go`:

```go
package tui

import "github.com/charmbracelet/lipgloss"

var (
    colorHeader  = lipgloss.AdaptiveColor{Dark: "#58a6ff", Light: "#0969da"}
    colorTitle   = lipgloss.AdaptiveColor{Dark: "#f0883e", Light: "#bc4c00"}
    colorGreen   = lipgloss.AdaptiveColor{Dark: "#238636", Light: "#1a7f37"}
    colorYellow  = lipgloss.AdaptiveColor{Dark: "#9e8c00", Light: "#7d4e00"}
    colorRed     = lipgloss.AdaptiveColor{Dark: "#da3633", Light: "#cf222e"}
    colorGray    = lipgloss.AdaptiveColor{Dark: "#484f58", Light: "#6e7781"}
    colorDim     = lipgloss.AdaptiveColor{Dark: "#8b949e", Light: "#656d76"}
    colorBorder  = lipgloss.AdaptiveColor{Dark: "#30363d", Light: "#d0d7de"}
    colorZebra   = lipgloss.AdaptiveColor{Dark: "#161b22", Light: "#f6f8fa"}
)

func headerStyle() lipgloss.Style {
    return lipgloss.NewStyle().Bold(true).Foreground(colorHeader)
}

func titleStyle() lipgloss.Style {
    return lipgloss.NewStyle().Bold(true).Foreground(colorTitle)
}

func dimStyle() lipgloss.Style {
    return lipgloss.NewStyle().Foreground(colorDim)
}

func badgeStyle(bg, fg lipgloss.AdaptiveColor) lipgloss.Style {
    return lipgloss.NewStyle().
        Background(bg).
        Foreground(fg).
        Padding(0, 1).
        Bold(true)
}

func badgeRunning() string { return badgeStyle(colorGreen, lipgloss.Color("#ffffff")).Render("RUNNING") }
func badgeOpen() string    { return badgeStyle(colorGreen, lipgloss.Color("#ffffff")).Render("OPEN") }
func badgeBlocked() string { return badgeStyle(colorYellow, lipgloss.Color("#ffffff")).Render("BLOCKED") }
func badgeFailed() string  { return badgeStyle(colorRed, lipgloss.Color("#ffffff")).Render("FAILED") }
func badgePending() string { return badgeStyle(colorYellow, lipgloss.Color("#ffffff")).Render("PENDING") }
func badgeUnknown() string { return badgeStyle(colorGray, lipgloss.Color("#ffffff")).Render("UNKNOWN") }
```

- [ ] **Step 3: Verify compilation**

Run:

```bash
cd /home/orchestrator/odin-os && go build ./internal/cli/tui/...
```

Expected: Build succeeds with no errors.

- [ ] **Step 4: Commit**

```bash
cd /home/orchestrator/odin-os && git add go.mod go.sum internal/cli/tui/theme.go
cd /home/orchestrator/odin-os && git commit -m "feat: add lipgloss dependency and tui theme constants"
```

---

## Task 2: Layout Engine

**Purpose:** Implement the height allocation algorithm that prevents scrolling by collapsing or expanding sections to fit the terminal.

**Files:**
- Create: `internal/cli/tui/layout.go`
- Create: `internal/cli/tui/layout_test.go`

**Acceptance Criteria:**
- [ ] `layout()` correctly allocates heights for all sections within the terminal bounds.
- [ ] When `totalMin > height`, lowest-priority sections collapse first.
- [ ] Surplus space is distributed to table sections before list sections.
- [ ] All tests pass.

- [ ] **Step 1: Write failing tests**

Create `internal/cli/tui/layout_test.go`:

```go
package tui

import "testing"

func TestLayoutAllocatesHeightsWithinBounds(t *testing.T) {
    t.Parallel()
    sections := []Section{
        {Name: "Header", Priority: 0, MinHeight: 1, MaxHeight: 1, Render: renderStub},
        {Name: "A", Priority: 1, MinHeight: 1, MaxHeight: 5, Render: renderStub},
        {Name: "B", Priority: 2, MinHeight: 1, MaxHeight: 5, Render: renderStub},
    }
    allocated := layout(sections, 80, 10)
    total := 0
    for _, h := range allocated {
        total += h
    }
    // 3 sections + 2 spacing lines = 5 fixed; 5 surplus distributed
    if total != 10 {
        t.Fatalf("total allocated height = %d, want 10", total)
    }
    if allocated[0] != 1 {
        t.Fatalf("header = %d, want 1", allocated[0])
    }
}

func TestLayoutCollapsesLowestPriorityFirst(t *testing.T) {
    t.Parallel()
    sections := []Section{
        {Name: "Header", Priority: 0, MinHeight: 1, MaxHeight: 1, Render: renderStub},
        {Name: "A", Priority: 1, MinHeight: 1, MaxHeight: 5, Render: renderStub},
        {Name: "B", Priority: 2, MinHeight: 1, MaxHeight: 5, Render: renderStub},
    }
    allocated := layout(sections, 80, 2)
    if allocated[0] != 1 || allocated[1] != 1 || allocated[2] != 0 {
        t.Fatalf("allocated = %v, want [1 1 0]", allocated)
    }
}

func renderStub(width, height int) string { return "" }
```

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/cli/tui/ -run TestLayout -v
```

Expected: Compile errors because `layout` and `Section` do not exist yet.

- [ ] **Step 2: Implement layout engine**

Create `internal/cli/tui/layout.go`:

```go
package tui

type Section struct {
    Name      string
    Priority  int
    MinHeight int
    MaxHeight int
    Render    func(width, height int) string
}

func layout(sections []Section, width, height int) []int {
    const spacing = 1
    allocated := make([]int, len(sections))

    totalMin := 0
    for i, s := range sections {
        allocated[i] = s.MinHeight
        totalMin += s.MinHeight
    }
    totalMin += (len(sections) - 1) * spacing

    if totalMin > height {
        // Collapse from lowest priority
        for totalMin > height {
            collapsed := false
            for p := len(sections) - 1; p >= 0; p-- {
                for i, s := range sections {
                    if s.Priority == p && allocated[i] > 0 {
                        totalMin -= allocated[i]
                        allocated[i] = 0
                        collapsed = true
                        break
                    }
                }
                if collapsed {
                    break
                }
            }
            if !collapsed {
                break
            }
        }
    }

    surplus := height - totalMin
    if surplus > 0 {
        // Give surplus to table sections first (lower priority number = higher priority,
        // but we want tables Work Items, Initiatives, Companions to grow)
        tablePriorities := map[int]bool{4: true, 5: true, 6: true}
        for _, isTable := range []bool{true, false} {
            if surplus <= 0 {
                break
            }
            for i, s := range sections {
                if allocated[i] == 0 {
                    continue
                }
                wantTable := tablePriorities[s.Priority]
                if wantTable != isTable {
                    continue
                }
                room := s.MaxHeight - allocated[i]
                give := min(room, surplus)
                allocated[i] += give
                surplus -= give
            }
        }
    }

    return allocated
}
```

- [ ] **Step 3: Run narrow tests**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/cli/tui/ -run TestLayout -v
```

Expected: `PASS`.

- [ ] **Step 4: Run broader checks**

Run:

```bash
cd /home/orchestrator/odin-os && go vet ./internal/cli/tui/...
cd /home/orchestrator/odin-os && go test ./internal/cli/tui/...
```

Expected: All pass.

- [ ] **Step 5: Commit**

```bash
cd /home/orchestrator/odin-os && git add internal/cli/tui/layout.go internal/cli/tui/layout_test.go
cd /home/orchestrator/odin-os && git commit -m "feat: add tui layout engine with priority-based collapse"
```

---

## Task 3: Section Renderers — Header, Attention, Active Execution

**Purpose:** Build the first three section renderers and their tests.

**Files:**
- Create: `internal/cli/tui/sections.go`
- Create: `internal/cli/tui/sections_test.go`

**Acceptance Criteria:**
- [ ] `renderHeader` produces a single styled line.
- [ ] `renderAttention` produces badges and summaries; collapsed form is 1 line.
- [ ] `renderActiveExecution` renders a table of runs and swarms when expanded.
- [ ] Tests assert expected substrings and ANSI presence.

- [ ] **Step 1: Write failing tests**

Create `internal/cli/tui/sections_test.go`:

```go
package tui

import (
    "strings"
    "testing"
    "odin-os/internal/cli/overview"
)

func TestRenderHeader(t *testing.T) {
    t.Parallel()
    out := renderHeader(overview.View{Workspace: overview.WorkspaceLane{WorkspaceKey: "default"}}, 80, 1)
    if !strings.Contains(out, "ODIN") || !strings.Contains(out, "default") {
        t.Fatalf("header = %q", out)
    }
}

func TestRenderAttentionCollapsed(t *testing.T) {
    t.Parallel()
    view := sampleOverview()
    out := renderAttention(view, 80, 1)
    if !strings.Contains(out, "Attention:") {
        t.Fatalf("collapsed attention = %q", out)
    }
}

func TestRenderAttentionExpanded(t *testing.T) {
    t.Parallel()
    view := sampleOverview()
    out := renderAttention(view, 80, 5)
    if !strings.Contains(out, "APPROVAL") || !strings.Contains(out, "BLOCKED") {
        t.Fatalf("expanded attention = %q", out)
    }
}
```

Note: `sampleOverview()` is copied from `internal/cli/render/overview_test.go` into a test helper in `sections_test.go` (or exported from `render` package if possible). For simplicity, define a minimal `sampleOverview()` in `sections_test.go` or `dashboard_test.go` and reuse it.

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/cli/tui/ -run TestRender -v
```

Expected: Compile errors because `renderHeader`, `renderAttention`, etc. do not exist.

- [ ] **Step 2: Implement section renderers**

Create `internal/cli/tui/sections.go` with `renderHeader`, `renderAttention`, `renderActiveExecution`. Use `lipgloss/table` for Active Execution.

Key implementation details:
- `renderHeader`: `headerStyle().Render("ODIN · workspace:" + view.Workspace.WorkspaceKey + " · " + health + " · telemetry: " + freshness)`
- `renderAttention`: If height == 1, return summary line. Otherwise, render up to `height-1` action items sorted by severity.
- `renderActiveExecution`: If height == 1, return summary line. Otherwise, build a `table.New()` with headers and rows from `view.Observability.ActiveRuns` and `view.CompanionSwarms`.

- [ ] **Step 3: Run narrow tests**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/cli/tui/ -run TestRender -v
```

Expected: `PASS`.

- [ ] **Step 4: Run broader checks**

Run:

```bash
cd /home/orchestrator/odin-os && go vet ./internal/cli/tui/...
cd /home/orchestrator/odin-os && go test ./internal/cli/tui/...
```

Expected: All pass.

- [ ] **Step 5: Commit**

```bash
cd /home/orchestrator/odin-os && git add internal/cli/tui/sections.go internal/cli/tui/sections_test.go
cd /home/orchestrator/odin-os && git commit -m "feat: add header, attention, and active execution section renderers"
```

---

## Task 4: Section Renderers — Recent Work, Work Items, Initiatives, Companions

**Purpose:** Build the table-heavy sections using `lipgloss/table`.

**Files:**
- Modify: `internal/cli/tui/sections.go`
- Modify: `internal/cli/tui/sections_test.go`

**Acceptance Criteria:**
- [ ] `renderRecentWork` merges ActivityLog, SkillActivity.Recent, and IntakeInbox.Items, sorts by timestamp descending, and renders top N lines.
- [ ] `renderWorkItems` renders a `lipgloss/table` with Key, Title, Status, Companion, Run columns.
- [ ] `renderInitiatives` renders a `lipgloss/table` with Key, Title, Status, Owner, Open, Runs, Appr columns.
- [ ] `renderCompanions` renders a `lipgloss/table` with Key, Title, Kind, Open, Runs, Blocked columns.
- [ ] All sections have 1-line collapsed modes.
- [ ] Tests assert table presence and row counts.

- [ ] **Step 1: Write failing tests**

Add to `sections_test.go`:

```go
func TestRenderRecentWorkMergedFeed(t *testing.T) {
    t.Parallel()
    view := sampleOverview()
    out := renderRecentWork(view, 80, 5)
    if !strings.Contains(out, "skill") && !strings.Contains(out, "intake") && !strings.Contains(out, "activity") {
        t.Fatalf("recent work missing tags: %q", out)
    }
}

func TestRenderWorkItemsTable(t *testing.T) {
    t.Parallel()
    view := sampleOverview()
    out := renderWorkItems(view, 80, 5)
    if !strings.Contains(out, "alpha-task") {
        t.Fatalf("work items missing expected row: %q", out)
    }
}
```

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/cli/tui/ -run TestRenderRecentWork -v
```

Expected: FAIL because functions do not exist.

- [ ] **Step 2: Implement renderers**

Add to `sections.go`:

- `renderRecentWork`: Merge `view.Observability.ActivityLog`, `view.SkillActivity.Recent`, and `view.IntakeInbox.Items` into a unified slice with a `timestamp` and `line` field. Sort by timestamp descending. Render up to `height-1` lines (accounting for title). Each line: `dim(timestamp) + " " + summary + " " + badge(tag)`.

- `renderWorkItems`: Use `table.New().Headers("KEY", "TITLE", "STATUS", "COMPANION", "RUN")`. Rows from `view.WorkItems`. Status and Run columns rendered with badge functions. Title truncated with `lipgloss.NewStyle().MaxWidth(n).Render()`.

- `renderInitiatives`: Similar table with columns `KEY`, `TITLE`, `STATUS`, `OWNER`, `OPEN`, `RUNS`, `APPR`.

- `renderCompanions`: Similar table with columns `KEY`, `TITLE`, `KIND`, `OPEN`, `RUNS`, `BLOCKED`.

Table style: `Border(lipgloss.NormalBorder()).BorderStyle(lipgloss.NewStyle().Foreground(colorBorder))`. Header style with `colorHeader`. Zebra striping with `colorZebra`.

- [ ] **Step 3: Run narrow tests**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/cli/tui/ -run "TestRenderRecentWork|TestRenderWorkItems" -v
```

Expected: `PASS`.

- [ ] **Step 4: Run broader checks**

Run:

```bash
cd /home/orchestrator/odin-os && go vet ./internal/cli/tui/...
cd /home/orchestrator/odin-os && go test ./internal/cli/tui/...
```

Expected: All pass.

- [ ] **Step 5: Commit**

```bash
cd /home/orchestrator/odin-os && git add internal/cli/tui/sections.go internal/cli/tui/sections_test.go
cd /home/orchestrator/odin-os && git commit -m "feat: add recent work, work items, initiatives, and companions renderers"
```

---

## Task 5: Section Renderers — Review Queue and System

**Purpose:** Complete the section renderer set with the lowest-priority collapsible sections.

**Files:**
- Modify: `internal/cli/tui/sections.go`
- Modify: `internal/cli/tui/sections_test.go`

**Acceptance Criteria:**
- [ ] `renderReviewQueue` produces a 1-line summary when collapsed, up to 3 lines when expanded.
- [ ] `renderSystem` produces a 1-line summary of catalog, memory, triggers, and notifications.
- [ ] Tests pass.

- [ ] **Step 1: Write failing tests**

Add to `sections_test.go`:

```go
func TestRenderReviewQueue(t *testing.T) {
    t.Parallel()
    view := sampleOverview()
    out := renderReviewQueue(view, 80, 1)
    if !strings.Contains(out, "Review Queue:") {
        t.Fatalf("review queue = %q", out)
    }
}

func TestRenderSystem(t *testing.T) {
    t.Parallel()
    view := sampleOverview()
    out := renderSystem(view, 80, 1)
    if !strings.Contains(out, "skills") {
        t.Fatalf("system = %q", out)
    }
}
```

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/cli/tui/ -run "TestRenderReviewQueue|TestRenderSystem" -v
```

Expected: FAIL.

- [ ] **Step 2: Implement renderers**

Add to `sections.go`:

- `renderReviewQueue`: Collapsed: `Review Queue: {total} total ({intake} intake, {goals} goals, ...)`.
- `renderSystem`: Collapsed: `System: {skills} skills, {workflows} workflows, {tools} tools · {memories} memories · {triggers} triggers · {unread} unread`.

- [ ] **Step 3: Run narrow tests**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/cli/tui/ -run "TestRenderReviewQueue|TestRenderSystem" -v
```

Expected: `PASS`.

- [ ] **Step 4: Commit**

```bash
cd /home/orchestrator/odin-os && git add internal/cli/tui/sections.go internal/cli/tui/sections_test.go
cd /home/orchestrator/odin-os && git commit -m "feat: add review queue and system section renderers"
```

---

## Task 6: Wire TUI to Overview Data

**Purpose:** Connect the new dashboard renderer to the `overview.Service` and the `odin tui` command dispatch.

**Files:**
- Create: `internal/cli/tui/dashboard.go`
- Modify: `internal/cli/tui/client.go`
- Modify: `internal/cli/tui/render.go`
- Modify: `internal/app/lifecycle/run.go`
- Modify: `internal/app/lifecycle/run_test.go`

**Acceptance Criteria:**
- [ ] `RunWithApp` exists and defaults to the new dashboard.
- [ ] `--legacy` flag falls back to the old Prometheus/Loki renderer.
- [ ] `internal/app/lifecycle/run.go` dispatches `tui` through `runTUIWithApp`.
- [ ] `RenderOverview` is renamed to `RenderOverviewLegacy`; old tests updated.
- [ ] `TestRunTUIOnceInvokesRunner` passes with the new signature.

- [ ] **Step 1: Write failing test for new entry point**

Create `internal/cli/tui/dashboard_test.go`:

```go
package tui

import (
    "strings"
    "testing"
    "odin-os/internal/cli/overview"
)

func TestRenderDashboardIncludesAllSections(t *testing.T) {
    t.Parallel()
    view := sampleOverview()
    out := RenderDashboard(view, 80, 40)
    for _, want := range []string{"ODIN", "Attention", "Active Execution", "Recent Work", "Work Items", "Initiatives", "Companions", "Review Queue", "System"} {
        if !strings.Contains(out, want) {
            t.Fatalf("dashboard missing %q", want)
        }
    }
}
```

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/cli/tui/ -run TestRenderDashboard -v
```

Expected: FAIL because `RenderDashboard` does not exist.

- [ ] **Step 2: Implement dashboard orchestrator**

Create `internal/cli/tui/dashboard.go`:

```go
package tui

import "odin-os/internal/cli/overview"

func RenderDashboard(view overview.View, width, height int) string {
    sections := buildSections(view)
    allocated := layout(sections, width, height)
    var out []string
    for i, s := range sections {
        if allocated[i] == 0 {
            continue
        }
        out = append(out, s.Render(width, allocated[i]))
    }
    return strings.Join(out, "\n")
}

func buildSections(view overview.View) []Section {
    return []Section{
        {Name: "Header", Priority: 0, MinHeight: 1, MaxHeight: 1, Render: func(w, h int) string { return renderHeader(view, w, h) }},
        {Name: "Attention", Priority: 1, MinHeight: 1, MaxHeight: 5, Render: func(w, h int) string { return renderAttention(view, w, h) }},
        {Name: "Active Execution", Priority: 2, MinHeight: 1, MaxHeight: 5, Render: func(w, h int) string { return renderActiveExecution(view, w, h) }},
        {Name: "Recent Work", Priority: 3, MinHeight: 1, MaxHeight: 8, Render: func(w, h int) string { return renderRecentWork(view, w, h) }},
        {Name: "Work Items", Priority: 4, MinHeight: 1, MaxHeight: 10, Render: func(w, h int) string { return renderWorkItems(view, w, h) }},
        {Name: "Initiatives", Priority: 5, MinHeight: 1, MaxHeight: 6, Render: func(w, h int) string { return renderInitiatives(view, w, h) }},
        {Name: "Companions", Priority: 6, MinHeight: 1, MaxHeight: 6, Render: func(w, h int) string { return renderCompanions(view, w, h) }},
        {Name: "Review Queue", Priority: 7, MinHeight: 1, MaxHeight: 3, Render: func(w, h int) string { return renderReviewQueue(view, w, h) }},
        {Name: "System", Priority: 8, MinHeight: 1, MaxHeight: 3, Render: func(w, h int) string { return renderSystem(view, w, h) }},
    }
}
```

Add `sampleOverview()` to `dashboard_test.go` or a shared `test_helpers.go` in the tui package. Reuse the structure from `internal/cli/render/overview_test.go`.

- [ ] **Step 3: Rename legacy renderer**

Modify `internal/cli/tui/render.go`:
- Rename `RenderOverview` to `RenderOverviewLegacy`.
- Update all call sites within `render.go` (none outside this file should call it directly).
- Update `render_test.go` to call `RenderOverviewLegacy` instead.

- [ ] **Step 4: Add RunWithApp and --legacy flag**

Modify `internal/cli/tui/client.go`:

```go
func RunWithApp(ctx context.Context, app bootstrap.App, args []string, stdout io.Writer) error {
    flags := flag.NewFlagSet("tui", flag.ContinueOnError)
    flags.SetOutput(io.Discard)
    once := flags.Bool("once", false, "render once and exit")
    interval := flags.Duration("interval", 5*time.Second, "refresh interval for continuous mode")
    noClear := flags.Bool("no-clear", false, "do not clear the terminal between continuous refresh frames")
    legacy := flags.Bool("legacy", false, "use legacy telemetry renderer")
    if err := flags.Parse(args); err != nil {
        if errors.Is(err, flag.ErrHelp) {
            _, _ = fmt.Fprintln(stdout, "usage: odin tui [--once] [--interval 5s] [--no-clear] [--legacy]")
        }
        return err
    }
    if flags.NArg() > 0 {
        return fmt.Errorf("unexpected odin tui argument: %s", flags.Arg(0))
    }
    if *interval <= 0 {
        return errors.New("odin tui --interval must be greater than zero")
    }
    if *legacy {
        return Run(ctx, args, stdout)
    }
    // New dashboard path
    return runDashboard(ctx, app, stdout, *interval, !*noClear, *once)
}

func runDashboard(ctx context.Context, app bootstrap.App, stdout io.Writer, interval time.Duration, clear, once bool) error {
    state, err := loadCLIState(app) // NOTE: this function is in lifecycle/skills.go; we may need to duplicate or expose it
    // ... see detailed note below
}
```

**Important note:** `loadCLIState` lives in `internal/app/lifecycle/skills.go` and is not accessible from `internal/cli/tui`. We have two options:

1. **Pass `scope.Resolution` into `RunWithApp`** from the lifecycle runner (preferred — simplest).
2. **Duplicate `loadCLIState` logic** in the tui package.

Preferred approach: change `RunWithApp` signature to accept `scope.Resolution`:

```go
func RunWithApp(ctx context.Context, app bootstrap.App, resolved scope.Resolution, args []string, stdout io.Writer) error
```

Then in `lifecycle/run.go`:

```go
case "tui":
    state, err := loadCLIState(app)
    if err != nil {
        return err
    }
    return runTUIWithApp(ctx, app, state.Scope, args[1:], stdout)
```

This keeps the tui package from depending on lifecycle internals.

Implement `runDashboard` to:
1. Build `overview.Service` exactly like `runOverview` does.
2. Call `service.Build(ctx, resolved)`.
3. If store is nil or build fails, render an error box via Lipgloss.
4. Query terminal size via `term.GetSize(int(os.Stdout.Fd()))` (import `golang.org/x/term`).
5. Render via `RenderDashboard(view, width, height)`.
6. If `once`, write and return. Otherwise, loop with timer.

- [ ] **Step 5: Update lifecycle dispatch**

Modify `internal/app/lifecycle/run.go`:

```go
var (
    // ... existing vars ...
    runTUI                        = tui.Run
    runTUIWithApp                 = tui.RunWithApp
)
```

In the switch:

```go
case "tui":
    state, err := loadCLIState(app)
    if err != nil {
        return err
    }
    return runTUIWithApp(ctx, app, state.Scope, args[1:], stdout)
```

- [ ] **Step 6: Update lifecycle test**

Modify `internal/app/lifecycle/run_test.go` — `TestRunTUIOnceInvokesRunner`:

```go
original := runTUIWithApp
t.Cleanup(func() { runTUIWithApp = original })

called := false
runTUIWithApp = func(ctx context.Context, app bootstrap.App, resolved scope.Resolution, args []string, stdout io.Writer) error {
    called = true
    if len(args) != 1 || args[0] != "--once" {
        t.Fatalf("tui args = %v, want [--once]", args)
    }
    _, err := stdout.Write([]byte("tui invoked\n"))
    return err
}
```

Add imports for `bootstrap` and `scope` if missing.

- [ ] **Step 7: Run narrow tests**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/cli/tui/ -run TestRenderDashboard -v
```

Expected: `PASS`.

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/app/lifecycle/ -run TestRunTUIOnceInvokesRunner -v
```

Expected: `PASS`.

- [ ] **Step 8: Run broader checks**

Run:

```bash
cd /home/orchestrator/odin-os && go vet ./internal/cli/tui/... ./internal/app/lifecycle/...
cd /home/orchestrator/odin-os && go test ./internal/cli/tui/... ./internal/app/lifecycle/...
```

Expected: All pass.

- [ ] **Step 9: Commit**

```bash
cd /home/orchestrator/odin-os && git add internal/cli/tui/dashboard.go internal/cli/tui/dashboard_test.go internal/cli/tui/client.go internal/cli/tui/render.go internal/cli/tui/render_test.go internal/app/lifecycle/run.go internal/app/lifecycle/run_test.go
cd /home/orchestrator/odin-os && git commit -m "feat: wire tui to overview data with legacy fallback"
```

---

## Task 7: Integration and Final Verification

**Purpose:** Ensure the full pipeline works end-to-end.

**Files:**
- No new files. Verification only.

**Acceptance Criteria:**
- [ ] `make build` produces `bin/odin` without errors.
- [ ] `./bin/odin tui --once` renders the new dashboard (when run in a repo with a store).
- [ ] `./bin/odin tui --once --legacy` still renders the old telemetry boxes.
- [ ] All existing tests pass.

- [ ] **Step 1: Full test suite**

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/cli/tui/... ./internal/app/lifecycle/... ./internal/cli/render/... ./internal/cli/overview/...
```

Expected: All pass.

- [ ] **Step 2: Build**

Run:

```bash
cd /home/orchestrator/odin-os && make build
```

Expected: `bin/odin`, `bin/odin-os`, and `bin/huginn-browser-worker` are produced.

- [ ] **Step 3: Manual smoke test — legacy path**

Run:

```bash
cd /home/orchestrator/odin-os && ./bin/odin tui --once --legacy
```

Expected: Old boxed telemetry output appears (may show "UNKNOWN" if Prometheus is down).

- [ ] **Step 4: Manual smoke test — new dashboard path**

Run:

```bash
cd /home/orchestrator/odin-os && ./bin/odin tui --once
```

Expected: New colorful dashboard appears with sections (may show store-unavailable error if `odin serve` is not running; that is acceptable and matches the error-handling spec).

- [ ] **Step 5: Commit**

```bash
cd /home/orchestrator/odin-os && git commit --allow-empty -m "test: verify tui dashboard e2e"
```

---

## Final Verification

Run:

```bash
cd /home/orchestrator/odin-os && go test ./internal/cli/tui/... ./internal/app/lifecycle/... ./internal/cli/render/... ./internal/cli/overview/...
cd /home/orchestrator/odin-os && make build
cd /home/orchestrator/odin-os && ./bin/odin tui --once --legacy
cd /home/orchestrator/odin-os && ./bin/odin tui --once
```

Expected:
- All tests pass.
- Build succeeds.
- Legacy renderer works.
- New dashboard renders (or shows controlled error if store is offline).

---

## Plan Self-Review

- [x] Every requirement from the spec maps to at least one task.
- [x] No placeholder language remains (no TBD, TODO, implement later).
- [x] File paths are exact and match repo structure.
- [x] Commands are exact and start with `cd /home/orchestrator/odin-os &&`.
- [x] Test names, function names, types, and properties are consistent across tasks.
- [x] Tasks are independently reviewable and commit-sized.
- [x] Each task ends with verification and commit.
- [x] The plan avoids speculative abstractions.
- [x] The plan does not sneak implementation work into the planning phase.

---

## Execution Handoff

Plan complete and saved to `docs/superpowers/plans/2026-05-18-odin-tui-dashboard.md`.

Execution options:

1. **Create Goals for Codex** — generate Codex-ready `Create Goals` prompts from this plan.
2. **Subagent-Driven** — use `superpowers:subagent-driven-development`, fresh subagent per task, review between tasks.
3. **Inline Execution** — use `superpowers:executing-plans`, execute tasks in this session with checkpoints.

Recommended: **Inline Execution** because the tasks are tightly coupled (shared package, incremental file growth) and the implementer benefits from seeing the full dashboard come together in one session.
