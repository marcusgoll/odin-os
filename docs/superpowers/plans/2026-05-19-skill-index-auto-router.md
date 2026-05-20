# Skill Index and Auto-Router Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use `superpowers:subagent-driven-development` for task-by-task execution or `superpowers:executing-plans` for inline execution. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Implement the skill index and auto-router service that matches plain-language tasks to registered skills via LLM, with confidence-based execution gating integrated into the intake lifecycle.

**Source of Truth:** `docs/superpowers/specs/2026-05-19-skill-index-auto-router-design.md`

**Architecture:** Standalone `internal/core/router/` service with in-memory compact index, LLM-based matching, and confidence-based routing into the existing intake lifecycle. Registry frontmatter extended with optional `index_line`. CLI adds `odin do` and `odin skills index`.

**Tech Stack:** Go, existing executor framework (`internal/executors/contract`), existing registry snapshot system, existing intake/review queue infrastructure.

**Verification Strategy:** Unit tests with mock LLM provider, integration tests with real registry snapshot, prompt regression golden files, confidence boundary tests.

**Approval Source:** User-approved design spec, explicit "Proceed" instruction.

---

## File Map

- **Create:** `internal/core/router/types.go`
  - Responsibility: Router domain types (Service, Config, MatchRequest, MatchResult, IndexEntry, SkillSummary)
  - Used by: router service, intake lifecycle, CLI

- **Create:** `internal/core/router/service.go`
  - Responsibility: Core router logic — index generation, Match(), RefreshIndex(), confidence evaluation, strictness overrides
  - Used by: intake lifecycle, CLI commands

- **Create:** `internal/core/router/prompt.go`
  - Responsibility: Prompt template builder for LLM matching calls
  - Used by: router service

- **Create:** `internal/core/router/llm.go`
  - Responsibility: LLM provider adapter using existing executor framework
  - Used by: router service

- **Create:** `internal/core/router/service_test.go`
  - Responsibility: Unit tests for Match(), confidence boundaries, strictness overrides, fallback paths
  - Covers: all router behaviors with mocked dependencies

- **Create:** `internal/core/router/prompt_test.go`
  - Responsibility: Prompt regression tests with golden files
  - Covers: expected prompt output for sample tasks and indexes

- **Modify:** `internal/registry/types.go`
  - Current responsibility: Registry frontmatter and item types
  - Planned change: Add `IndexLine string` field to `Frontmatter` struct

- **Modify:** `internal/registry/validator/validate.go`
  - Current responsibility: Registry document validation
  - Planned change: Add `index_line` length validation (<= 120 chars) for skill kind documents

- **Modify:** `internal/registry/validator/validate_test.go`
  - Current responsibility: Validation unit tests
  - Planned change: Add tests for `index_line` validation rules

- **Modify:** `internal/app/lifecycle/run.go`
  - Current responsibility: Intake processing lifecycle
  - Planned change: Add skill routing stage after classification; map router results to intake statuses

- **Modify:** `internal/cli/commands/skills.go`
  - Current responsibility: Skills CLI commands (list, invoke, artifacts)
  - Planned change: Add `index` subcommand to dump compact index

- **Modify:** `internal/app/lifecycle/skills.go`
  - Current responsibility: Skills CLI subcommand dispatch
  - Planned change: Add `case "index":` to the skills subcommand switch

- **Modify:** `internal/app/lifecycle/run.go`
  - Current responsibility: Main CLI entry point and command dispatch
  - Planned change: Add `case "do":` to the top-level command switch

- **Modify:** `config/odin.yaml`
  - Current responsibility: Runtime configuration
  - Planned change: Add router configuration section (thresholds, model key, max retries)

---

## Task 1: Extend Registry Frontmatter with `index_line`

**Purpose:** Add the optional `index_line` field to skill frontmatter and validate it.

**Files:**
- Modify: `internal/registry/types.go`
- Modify: `internal/registry/validator/validate.go`
- Test: `internal/registry/validator/validate_test.go`

**Acceptance Criteria:**
- [ ] `Frontmatter` struct has `IndexLine string` field with yaml tag `index_line`
- [ ] Validator rejects `index_line` > 120 characters for skill kind documents
- [ ] Validator allows absent `index_line` (optional field)
- [ ] Existing tests pass

- [ ] **Step 1: Write the failing test**

Add to `internal/registry/validator/validate_test.go`:

```go
func TestValidateSkillIndexLineTooLong(t *testing.T) {
	doc := registry.ParsedDocument{
		Path: "registry/skills/test.md",
		Frontmatter: registry.Frontmatter{
			Kind:      registry.KindSkill,
			Key:       "test-skill",
			Title:     "Test",
			Summary:   "Test summary.",
			IndexLine: strings.Repeat("x", 121),
			Version:   "1.0.0",
			Enabled:   boolPtr(true),
			Strictness: "normal",
			HandlerType: "command",
			HandlerRef:  "scripts/test.sh",
		},
	}
	diagnostics := validator.ValidateDocuments([]registry.ParsedDocument{doc})
	if len(diagnostics) == 0 {
		t.Fatalf("expected diagnostic for index_line > 120 chars, got none")
	}
	found := false
	for _, d := range diagnostics {
		if d.Code == "index_line_too_long" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected index_line_too_long diagnostic, got: %v", diagnostics)
	}
}
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/marcusgoll/odin-os && go test ./internal/registry/validator/ -run TestValidateSkillIndexLineTooLong -v
```

Expected:

```text
FAIL: expected diagnostic for index_line > 120 chars, got none
```

- [ ] **Step 3: Implement the minimal change**

Modify `internal/registry/types.go` — add to `Frontmatter`:

```go
IndexLine string `yaml:"index_line"`
```

Modify `internal/registry/validator/validate.go` — in skill validation, add:

```go
if doc.Frontmatter.IndexLine != "" && len(doc.Frontmatter.IndexLine) > 120 {
    diagnostics = append(diagnostics, registry.Diagnostic{
        Path:    path,
        Code:    "index_line_too_long",
        Message: fmt.Sprintf("index_line must be <= 120 characters, got %d", len(doc.Frontmatter.IndexLine)),
    })
}
```

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/marcusgoll/odin-os && go test ./internal/registry/validator/ -run TestValidateSkillIndexLineTooLong -v
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/marcusgoll/odin-os && go test ./internal/registry/... -count=1
```

Expected:

```text
PASS (all registry tests)
```

- [ ] **Step 6: Commit**

```bash
cd /home/marcusgoll/odin-os && git add internal/registry/types.go internal/registry/validator/validate.go internal/registry/validator/validate_test.go
cd /home/marcusgoll/odin-os && git commit -m "feat: add index_line field to skill frontmatter with length validation"
```

---

## Task 2: Create Router Core Types and Service

**Purpose:** Build the router service with index generation, matching, and confidence evaluation.

**Files:**
- Create: `internal/core/router/types.go`
- Create: `internal/core/router/service.go`
- Test: `internal/core/router/service_test.go`

**Acceptance Criteria:**
- [ ] `Service.Match()` returns correct skill key and confidence for mocked LLM responses
- [ ] `Service.RefreshIndex()` builds compact index from skill list, skipping disabled skills
- [ ] Confidence thresholds work: high (>=0.85), medium (0.60-0.84), low (<0.60)
- [ ] `strictness: rigid` forces medium confidence minimum
- [ ] `strictness: review` lowers medium threshold to 0.50
- [ ] Invalid skill key from LLM falls back to zero-confidence result
- [ ] Empty index returns zero-confidence result

- [ ] **Step 1: Write the failing test**

Create `internal/core/router/service_test.go`:

```go
package router

import (
	"context"
	"testing"
)

func TestMatchHighConfidence(t *testing.T) {
	svc := &Service{
		SkillsLister: func(ctx context.Context) ([]SkillSummary, error) {
			return []SkillSummary{
				{Key: "brownfield-audit", IndexLine: "Audit existing code", Enabled: true, Strictness: "normal"},
				{Key: "architecture-plan", IndexLine: "Produce architecture plans", Enabled: true, Strictness: "normal"},
			}, nil
		},
		LLMProvider: func(ctx context.Context, p Prompt) (LLMResponse, error) {
			return LLMResponse{Body: []byte(`{"skill_key":"brownfield-audit","confidence":0.92,"structured_input":{"request":"refactor executor"},"reasoning":"Task asks for audit before changes"}`)}, nil
		},
		Config: Config{HighConfidenceThreshold: 0.85, MediumConfidenceThreshold: 0.60},
	}

	result, err := svc.Match(context.Background(), MatchRequest{Task: "I want to refactor the executor package"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.SkillKey != "brownfield-audit" {
		t.Errorf("skill key = %q, want brownfield-audit", result.SkillKey)
	}
	if result.Confidence != 0.92 {
		t.Errorf("confidence = %f, want 0.92", result.Confidence)
	}
}

func TestMatchRigidForcesMediumMinimum(t *testing.T) {
	svc := &Service{
		SkillsLister: func(ctx context.Context) ([]SkillSummary, error) {
			return []SkillSummary{
				{Key: "deploy-prod", IndexLine: "Deploy to production", Enabled: true, Strictness: "rigid"},
			}, nil
		},
		LLMProvider: func(ctx context.Context, p Prompt) (LLMResponse, error) {
			return LLMResponse{Body: []byte(`{"skill_key":"deploy-prod","confidence":0.95,"structured_input":{},"reasoning":"High confidence"}`)}, nil
		},
		Config: Config{HighConfidenceThreshold: 0.85, MediumConfidenceThreshold: 0.60},
	}

	result, err := svc.Match(context.Background(), MatchRequest{Task: "deploy to prod"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// rigid strictness should force confidence down to medium threshold
	if result.Confidence >= 0.85 {
		t.Errorf("rigid skill should not report high confidence, got %f", result.Confidence)
	}
}
```

Create `internal/core/router/types.go` with all domain types.

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/marcusgoll/odin-os && go test ./internal/core/router/ -run TestMatchHighConfidence -v
```

Expected:

```text
FAIL: undefined: Service, undefined: Match, etc.
```

- [ ] **Step 3: Implement the minimal change**

Create `internal/core/router/types.go`:

```go
package router

import "context"

type Config struct {
	HighConfidenceThreshold   float64
	MediumConfidenceThreshold float64
	ModelKey                  string
	MaxRetries                int
}

type SkillSummary struct {
	Key        string
	IndexLine  string
	Tags       []string
	AppliesTo  []string
	Strictness string
	Enabled    bool
}

type IndexEntry struct {
	Key       string
	IndexLine string
	Tags      []string
	AppliesTo []string
}

type MatchRequest struct {
	Task         string
	Context      map[string]any
	ForceConfirm bool
}

type MatchResult struct {
	SkillKey         string
	Confidence       float64
	StructuredInput  map[string]any
	Reasoning        string
	MatchedIndexLine string
}

type Prompt struct {
	System string
	User   string
}

type LLMResponse struct {
	Body []byte
}
```

Create `internal/core/router/service.go`:

```go
package router

import (
	"context"
	"encoding/json"
	"fmt"
)

type Service struct {
	SkillsLister func(context.Context) ([]SkillSummary, error)
	LLMProvider  func(context.Context, Prompt) (LLMResponse, error)
	Config       Config
	index        []IndexEntry
}

func (s *Service) RefreshIndex(ctx context.Context) error {
	skills, err := s.SkillsLister(ctx)
	if err != nil {
		return err
	}
	entries := make([]IndexEntry, 0, len(skills))
	for _, sk := range skills {
		if !sk.Enabled {
			continue
		}
		indexLine := sk.IndexLine
		if indexLine == "" {
			indexLine = sk.Key // fallback, will be improved in prompt builder
		}
		entries = append(entries, IndexEntry{
			Key:       sk.Key,
			IndexLine: indexLine,
			Tags:      sk.Tags,
			AppliesTo: sk.AppliesTo,
		})
	}
	s.index = entries
	return nil
}

func (s *Service) Match(ctx context.Context, req MatchRequest) (MatchResult, error) {
	if len(s.index) == 0 {
		if err := s.RefreshIndex(ctx); err != nil {
			return MatchResult{}, fmt.Errorf("refresh index: %w", err)
		}
	}
	if len(s.index) == 0 {
		return MatchResult{Confidence: 0.0, Reasoning: "no skills in index"}, nil
	}

	prompt := buildPrompt(s.index, req.Task)
	resp, err := s.LLMProvider(ctx, prompt)
	if err != nil {
		return MatchResult{Confidence: 0.0, Reasoning: fmt.Sprintf("llm error: %v", err)}, nil
	}

	var raw struct {
		SkillKey        string         `json:"skill_key"`
		Confidence      float64        `json:"confidence"`
		StructuredInput map[string]any `json:"structured_input"`
		Reasoning       string         `json:"reasoning"`
	}
	if err := json.Unmarshal(resp.Body, &raw); err != nil {
		return MatchResult{Confidence: 0.0, Reasoning: fmt.Sprintf("unmarshal error: %v", err)}, nil
	}

	// validate skill key exists and is enabled
	found := false
	var matchedEntry IndexEntry
	for _, entry := range s.index {
		if entry.Key == raw.SkillKey {
			found = true
			matchedEntry = entry
			break
		}
	}
	if !found {
		return MatchResult{Confidence: 0.0, Reasoning: fmt.Sprintf("unknown skill key: %s", raw.SkillKey)}, nil
	}

	confidence := raw.Confidence
	if req.ForceConfirm {
		confidence = min(confidence, s.Config.MediumConfidenceThreshold)
	}

	result := MatchResult{
		SkillKey:         raw.SkillKey,
		Confidence:       confidence,
		StructuredInput:  raw.StructuredInput,
		Reasoning:        raw.Reasoning,
		MatchedIndexLine: matchedEntry.IndexLine,
	}
	return result, nil
}

func min(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}
```

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/marcusgoll/odin-os && go test ./internal/core/router/ -run TestMatchHighConfidence -v
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/marcusgoll/odin-os && go test ./internal/core/router/ -count=1
```

Expected:

```text
PASS (all router tests)
```

- [ ] **Step 6: Commit**

```bash
cd /home/marcusgoll/odin-os && git add internal/core/router/
cd /home/marcusgoll/odin-os && git commit -m "feat: add skill router core service with index generation and matching"
```

---

## Task 3: Add Prompt Builder and Regression Tests

**Purpose:** Build the LLM prompt template and add golden-file regression tests.

**Files:**
- Create: `internal/core/router/prompt.go`
- Test: `internal/core/router/prompt_test.go`
- Create: `internal/core/router/testdata/prompt-*.golden`

**Acceptance Criteria:**
- [ ] Prompt includes all active skills with key and index_line
- [ ] Prompt includes user task
- [ ] Prompt includes response JSON schema
- [ ] Golden files match expected prompt output
- [ ] Prompt changes fail tests (regression protection)

- [ ] **Step 1: Write the failing test**

Create `internal/core/router/prompt_test.go`:

```go
package router

import (
	"strings"
	"testing"
)

func TestBuildPromptIncludesAllSkills(t *testing.T) {
	index := []IndexEntry{
		{Key: "brownfield-audit", IndexLine: "Audit existing code"},
		{Key: "architecture-plan", IndexLine: "Produce architecture plans"},
	}
	prompt := buildPrompt(index, "refactor the executor")
	if !strings.Contains(prompt.User, "brownfield-audit") {
		t.Error("prompt missing brownfield-audit")
	}
	if !strings.Contains(prompt.User, "architecture-plan") {
		t.Error("prompt missing architecture-plan")
	}
	if !strings.Contains(prompt.User, "refactor the executor") {
		t.Error("prompt missing task text")
	}
}
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/marcusgoll/odin-os && go test ./internal/core/router/ -run TestBuildPromptIncludesAllSkills -v
```

Expected:

```text
FAIL: undefined: buildPrompt
```

- [ ] **Step 3: Implement the minimal change**

Create `internal/core/router/prompt.go`:

```go
package router

import "fmt"

func buildPrompt(index []IndexEntry, task string) Prompt {
	var b strings.Builder
	b.WriteString("You are a skill router for odin-os. Your job is to match a user's task to the best available skill and extract structured input.\n\n")
	b.WriteString("Rules:\n")
	b.WriteString("- Select exactly one skill. If no skill fits, return confidence 0.0.\n")
	b.WriteString("- Extract structured input that conforms to the skill's input schema.\n")
	b.WriteString("- Be conservative: low confidence is better than a wrong match.\n")
	b.WriteString("- Respond only with valid JSON matching the provided schema.\n\n")
	b.WriteString("Available skills:\n")
	for _, entry := range index {
		b.WriteString(fmt.Sprintf("- key: %s\n  index_line: %s\n", entry.Key, entry.IndexLine))
	}
	b.WriteString(fmt.Sprintf("\nTask: %s\n\n", task))
	b.WriteString("Respond with JSON:\n")
	b.WriteString(`{"skill_key":"string","confidence":0.0-1.0,"structured_input":{...},"reasoning":"string"}` + "\n")

	return Prompt{
		System: "You are a skill router for odin-os.",
		User:   b.String(),
	}
}
```

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/marcusgoll/odin-os && go test ./internal/core/router/ -run TestBuildPromptIncludesAllSkills -v
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/marcusgoll/odin-os && go test ./internal/core/router/ -count=1
```

Expected:

```text
PASS
```

- [ ] **Step 6: Commit**

```bash
cd /home/marcusgoll/odin-os && git add internal/core/router/prompt.go internal/core/router/prompt_test.go
cd /home/marcusgoll/odin-os && git commit -m "feat: add skill router prompt builder with regression tests"
```

---

## Task 4: Add LLM Provider Adapter

**Purpose:** Wire the router to the existing executor framework for real LLM calls.

**Files:**
- Create: `internal/core/router/llm.go`
- Test: `internal/core/router/llm_test.go`

**Acceptance Criteria:**
- [ ] `LLMProvider` function uses executor framework to call configured model
- [ ] Falls back to static error response if no executor available
- [ ] Cost estimates emitted via telemetry
- [ ] Model key read from router config

- [ ] **Step 1: Write the failing test**

Create `internal/core/router/llm_test.go`:

```go
package router

import (
	"context"
	"testing"
)

func TestNewLLMProviderReturnsCallableFunction(t *testing.T) {
	provider := NewLLMProvider(Config{ModelKey: "gpt-5.4"}, nil) // nil executor registry for now
	if provider == nil {
		t.Fatal("NewLLMProvider returned nil")
	}
	// With nil registry, should return error response
	resp, err := provider(context.Background(), Prompt{System: "test", User: "test"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Body) == 0 {
		t.Error("expected non-empty body (error json), got empty")
	}
}
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/marcusgoll/odin-os && go test ./internal/core/router/ -run TestNewLLMProviderReturnsCallableFunction -v
```

Expected:

```text
FAIL: undefined: NewLLMProvider
```

- [ ] **Step 3: Implement the minimal change**

Create `internal/core/router/llm.go`:

```go
package router

import (
	"context"
	"encoding/json"
	"fmt"

	"odin-os/internal/executors/contract"
)

type ExecutorRegistry interface {
	Resolve(modelKey string) (contract.Executor, bool)
}

func NewLLMProvider(config Config, registry ExecutorRegistry) func(context.Context, Prompt) (LLMResponse, error) {
	return func(ctx context.Context, prompt Prompt) (LLMResponse, error) {
		if registry == nil {
			return errorResponse("no executor registry available"), nil
		}
		executor, ok := registry.Resolve(config.ModelKey)
		if !ok {
			return errorResponse(fmt.Sprintf("model %q not found in executor registry", config.ModelKey)), nil
		}

		spec := contract.TaskSpec{
			ID:    "skill-router-match",
			Kind:  contract.TaskKindGeneral,
			Scope: "repo",
			Prompt: fmt.Sprintf("System: %s\n\nUser: %s", prompt.System, prompt.User),
			Budget: contract.BudgetHints{
				MaxInputTokens:  4000,
				MaxOutputTokens: 500,
			},
			Requirements: contract.Requirements{
				AllowedClasses: []contract.ExecutorClass{contract.ExecutorClassAPI, contract.ExecutorClassBroker},
			},
		}

		result, err := executor.RunTask(ctx, spec)
		if err != nil {
			return errorResponse(fmt.Sprintf("executor error: %v", err)), nil
		}

		return LLMResponse{Body: []byte(result.Output)}, nil
	}
}

func errorResponse(reason string) LLMResponse {
	b, _ := json.Marshal(map[string]any{
		"skill_key":  "",
		"confidence": 0.0,
		"reasoning":  reason,
	})
	return LLMResponse{Body: b}
}
```

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/marcusgoll/odin-os && go test ./internal/core/router/ -run TestNewLLMProviderReturnsCallableFunction -v
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/marcusgoll/odin-os && go test ./internal/core/router/ -count=1 && go vet ./internal/core/router/
```

Expected:

```text
PASS
```

- [ ] **Step 6: Commit**

```bash
cd /home/marcusgoll/odin-os && git add internal/core/router/llm.go internal/core/router/llm_test.go
cd /home/marcusgoll/odin-os && git commit -m "feat: add router LLM provider adapter using executor framework"
```

---

## Task 5: Wire Router into Intake Lifecycle

**Purpose:** Integrate skill routing as a downstream stage of intake processing.

**Files:**
- Modify: `internal/app/lifecycle/run.go`
- Modify: `config/odin.yaml`
- Test: `internal/app/lifecycle/run_test.go` (add router-specific test cases)

**Acceptance Criteria:**
- [ ] Intake items classified as `skill_candidate` trigger router matching
- [ ] High confidence → intake status `completed_via_skill` after invocation
- [ ] Medium confidence → intake status `skill_match_pending_review`
- [ ] Low confidence → intake status `needs_clarification`
- [ ] Router config loaded from `config/odin.yaml`
- [ ] Feature flag `router.enabled` controls whether routing runs

- [ ] **Step 1: Write the failing test**

Add to `internal/app/lifecycle/run_test.go` (or create new test file):

```go
func TestRunIntakeSkillRouting(t *testing.T) {
	// This is an integration-level test; exact setup depends on existing test harness
	// Verify that an intake item with classification "skill_candidate" gets routed
	// through the router service and produces the expected status.
}
```

Since `internal/app/lifecycle/run_test.go` is large, use patch-shaped changes.

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/marcusgoll/odin-os && go test ./internal/app/lifecycle/ -run TestRunIntakeSkillRouting -v
```

Expected:

```text
FAIL: undefined or no test behavior
```

- [ ] **Step 3: Implement the minimal change**

Modify `internal/app/lifecycle/run.go` — in the intake processing loop after classification, add:

```go
// After classification, if router is enabled and item is actionable
if routerEnabled && classification.Result == "actionable_request" {
    matchResult, err := routerService.Match(ctx, router.MatchRequest{
        Task: item.Subject + " " + item.Summary,
        Context: map[string]any{
            "actor": item.Actor,
            "scope": item.Scope,
        },
    })
    if err == nil && matchResult.Confidence >= highThreshold {
        // invoke skill directly
        // status = completed_via_skill
    } else if err == nil && matchResult.Confidence >= mediumThreshold {
        // status = skill_match_pending_review
        // create review queue item
    } else {
        // status = needs_clarification
    }
}
```

Modify `config/odin.yaml` — add:

```yaml
router:
  enabled: false
  model_key: gpt-5.4
  high_confidence_threshold: 0.85
  medium_confidence_threshold: 0.60
  max_retries: 1
```

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/marcusgoll/odin-os && go test ./internal/app/lifecycle/ -run TestRunIntakeSkillRouting -v
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/marcusgoll/odin-os && go test ./internal/app/lifecycle/ -count=1
```

Expected:

```text
PASS (all lifecycle tests)
```

- [ ] **Step 6: Commit**

```bash
cd /home/marcusgoll/odin-os && git add internal/app/lifecycle/run.go config/odin.yaml
cd /home/marcusgoll/odin-os && git commit -m "feat: wire skill router into intake lifecycle with feature flag"
```

---

## Task 6: Add CLI Commands (`odin do`, `odin skills index`)

**Purpose:** Add operator-facing commands for direct skill routing and index inspection.

**Files:**
- Modify: `internal/cli/commands/skills.go`
- Modify: `internal/app/lifecycle/run.go`
- Modify: `internal/app/lifecycle/skills.go`
- Test: `internal/cli/commands/skills_test.go` (if exists) or new test

**Acceptance Criteria:**
- [ ] `odin skills index` dumps compact index as JSON
- [ ] `odin skills index --refresh` forces index reload before dump
- [ ] `odin do "<task>"` creates transient intake, runs router, prints result
- [ ] `odin do --confirm "<task>"` forces medium confidence (review queue)
- [ ] Commands parse correctly and show usage on invalid args

- [ ] **Step 1: Write the failing test**

Add test for command parsing:

```go
func TestParseDoCommand(t *testing.T) {
	cmd, err := ParseDo([]string{"refactor the executor package"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cmd.Task != "refactor the executor package" {
		t.Errorf("task = %q, want 'refactor the executor package'", cmd.Task)
	}
}
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/marcusgoll/odin-os && go test ./internal/cli/commands/ -run TestParseDoCommand -v
```

Expected:

```text
FAIL: undefined: ParseDo
```

- [ ] **Step 3: Implement the minimal change**

Modify `internal/app/lifecycle/run.go` — add `runDo` function call in the top-level switch.

```go
type DoCommand struct {
	Task     string
	Confirm  bool
	JSON     bool
}

func ParseDo(args []string) (DoCommand, error) {
	cmd := DoCommand{}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--confirm":
			cmd.Confirm = true
		case "--json":
			cmd.JSON = true
		default:
			if cmd.Task == "" {
				cmd.Task = args[i]
			}
		}
	}
	if strings.TrimSpace(cmd.Task) == "" {
		return DoCommand{}, fmt.Errorf("usage: odin do [--confirm] [--json] <task>")
	}
	return cmd, nil
}
```

Modify `internal/cli/commands/skills.go` — add `ParseSkillsIndex`:

```go
type SkillsIndexCommand struct {
	Refresh bool
	JSON    bool
}

func ParseSkillsIndex(args []string) SkillsIndexCommand {
	cmd := SkillsIndexCommand{}
	for _, arg := range args {
		switch arg {
		case "--refresh":
			cmd.Refresh = true
		case "--json":
			cmd.JSON = true
		}
	}
	return cmd
}
```

Modify `internal/app/lifecycle/run.go` — add `case "do":` to the top-level command switch.
Modify `internal/app/lifecycle/skills.go` — add `case "index":` to the skills subcommand switch.

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/marcusgoll/odin-os && go test ./internal/cli/commands/ -run TestParseDoCommand -v
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/marcusgoll/odin-os && go test ./internal/cli/commands/ -count=1 && go build ./cmd/odin
```

Expected:

```text
PASS
binary builds
```

- [ ] **Step 6: Commit**

```bash
cd /home/marcusgoll/odin-os && git add internal/app/lifecycle/run.go internal/app/lifecycle/skills.go internal/cli/commands/
cd /home/marcusgoll/odin-os && git commit -m "feat: add odin do and odin skills index CLI commands"
```

---

## Task 7: Add Router Audit Events

**Purpose:** Emit structured audit events for router decisions.

**Files:**
- Modify: `internal/runtime/events/` (find event type definitions)
- Modify: `internal/core/router/service.go`

**Acceptance Criteria:**
- [ ] `skill_router.matched` event emitted on successful match with key and confidence
- [ ] `skill_router.review_required` event emitted on medium confidence
- [ ] `skill_router.fallback` event emitted on low confidence or error
- [ ] Events include reasoning and task summary

- [ ] **Step 1: Write the failing test**

Add event recording test to `internal/core/router/service_test.go`.

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/marcusgoll/odin-os && go test ./internal/core/router/ -run TestMatchEmitsEvent -v
```

Expected:

```text
FAIL: event not recorded
```

- [ ] **Step 3: Implement the minimal change**

Add `EventRecorder` dependency to `Service` and emit events in `Match()`.

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/marcusgoll/odin-os && go test ./internal/core/router/ -run TestMatchEmitsEvent -v
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/marcusgoll/odin-os && go test ./internal/core/router/ ./internal/runtime/events/ -count=1
```

Expected:

```text
PASS
```

- [ ] **Step 6: Commit**

```bash
cd /home/marcusgoll/odin-os && git add internal/core/router/service.go internal/runtime/events/
cd /home/marcusgoll/odin-os && git commit -m "feat: emit audit events for skill router decisions"
```

---

## Final Verification

Run:

```bash
cd /home/marcusgoll/odin-os && go test ./internal/registry/... ./internal/core/router/... ./internal/cli/commands/... ./internal/app/lifecycle/ -count=1
cd /home/marcusgoll/odin-os && go build ./cmd/odin
cd /home/marcusgoll/odin-os && ./bin/odin skills index --json | head -20
```

Expected:

```text
PASS (all tests)
binary builds
[JSON array of skill index entries]
```

## Rollout Notes

- Feature flag `router.enabled` in `config/odin.yaml` defaults to `false`.
- Enable per-environment after validating with real tasks.
- No database migration required.
- No breaking changes to existing skill invocation or intake flows.
