---
title: Skill Index and Auto-Router Design
date: 2026-05-19
status: draft
scope: odin-os skill router v1
---

# Skill Index and Auto-Router Design

## Purpose

Enable odin-os to automatically match plain-language tasks to registered skills,
extract structured input, and execute with appropriate confidence-based gating.

This design covers v1 only: single-skill matching, LLM-only routing, and
integration with the existing intake lifecycle.

## Decisions Summary

| Decision | Choice |
|---|---|
| Execution behavior | Hybrid: high confidence executes immediately; medium confidence creates review queue item; low confidence falls back to `needs_clarification` |
| Integration model | Router as downstream stage of existing intake system |
| Matching engine | LLM-only with compact index |
| Skill index format | `index_line` field (new, optional, falls back to `summary`) |
| Task-to-skill cardinality | Strict single-skill for v1 |
| Input extraction | Single LLM call returns matched key + confidence + structured input |
| Architecture | Standalone Router Service in `internal/core/router/` |

## Audit Summary

Inspected:

- `registry/skills/*.md` — skill frontmatter and schema patterns
- `internal/skills/types.go` — `Skill`, `SkillSpec`, `InvokeRequest`, `InvokeResponse`
- `internal/skills/service.go` — `List()`, `Get()`, `Invoke()`
- `internal/skills/invoke.go` — invocation policy, handler execution, review artifact recording
- `internal/core/intake/envelope.go` — `SourceEnvelope`, validation
- `internal/core/skillbinding/binding.go` — skill invocation binding shape
- `internal/app/lifecycle/run.go` — intake processing lifecycle
- `internal/cli/commands/intake.go` — intake CLI surface
- `docs/contracts/registry-format.md` — registry manifest contract
- `docs/superpowers/specs/2026-05-10-classification-dedupe-routing-design.md` — intake routing design
- `config/models.yaml` — available LLM adapters and capabilities

Verified the repo-local operator path with a temporary `ODIN_ROOT`:

```bash
go test ./internal/skills/... -count=1
go build -o ./bin/odin ./cmd/odin
tmp="$(mktemp -d)"
ODIN_ROOT="$tmp" ./bin/odin skills list --json
ODIN_ROOT="$tmp" ./bin/odin skills invoke triage-skill --input '{"message":"hello"}' --json
rm -rf "$tmp"
```

## Existing State

The skill runtime is already implemented:

- `registry/skills/*.md` defines skills with YAML frontmatter and Markdown sections.
- `internal/skills/service.go` loads skills from the registry snapshot, lists them,
  retrieves by key, and invokes them through restricted command execution.
- Skills declare `input_schema` and `output_schema` in frontmatter.
- Invocation flows through policy resolution, mutation authorization, handler
  resolution, restricted command execution, and review artifact recording.
- The intake system (`internal/core/intake/`) already classifies, dedupes, and
  routes raw input. It persists to SQLite and emits audit events.
- The review queue (`internal/runtime/reviewqueue/`) handles skill artifacts,
  approvals, and rejections.
- Multiple LLM executors exist (`internal/executors/`) with capability-based
  routing and cost tracking.

What is missing:

- No automatic skill matching from natural language.
- No compact skill index optimized for LLM context windows.
- No structured input extraction from plain language.
- No confidence-based execution gating.

## Reused Components

- `internal/skills/service.go` — `List()`, `Get()`, `Invoke()` for skill loading and execution.
- `internal/core/intake/` — intake envelope, classification, and status lifecycle.
- `internal/runtime/reviewqueue/` — review queue for medium-confidence matches.
- `internal/runtime/events/` — audit event emission.
- `internal/executors/` — LLM call infrastructure (prompt, adapter, retry, cost tracking).
- `internal/registry/` — registry snapshot loading and watching.
- `internal/cli/commands/intake.go` — existing intake CLI parsing.
- `internal/store/sqlite/` — existing persistence authority.

## New Components

### 1. `internal/core/router/` — Router Service

New package. Owns skill index generation, LLM matching, and confidence evaluation.

```go
package router

import "context"

type Service struct {
	SkillsLister func(context.Context) ([]SkillSummary, error)
	LLMProvider  func(context.Context, Prompt) (LLMResponse, error)
	Config       Config
	index        []IndexEntry
}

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

func (s *Service) Match(ctx context.Context, req MatchRequest) (MatchResult, error)
func (s *Service) RefreshIndex(ctx context.Context) error
```

**Index generation:**
- Call `SkillsLister` to enumerate active skills.
- Map each skill to an `IndexEntry`:
  - `IndexLine` = `index_line` frontmatter field if present, else `summary`.
  - Skip disabled skills.
- Store in-memory slice `index`.
- Refresh on registry snapshot reload events (via watcher or explicit call).

**Match algorithm:**
1. Build compact index string from `index`.
2. Build prompt: system instruction + index + user task + response JSON schema.
3. Call `LLMProvider` with the prompt.
4. Parse response into `MatchResult`.
5. Validate:
   - `SkillKey` exists in index and skill is enabled.
   - `StructuredInput` conforms to skill's `input_schema` (basic type check).
6. Return result.

**Confidence thresholds (default):**
- `>= 0.85` — High
- `0.60 - 0.84` — Medium
- `< 0.60` — Low

**Per-skill strictness override:**
- `strictness: rigid` — always medium confidence minimum (requires review queue).
- `strictness: review` — medium threshold lowered to 0.50.
- `strictness: normal` or absent — standard thresholds.

### 2. Registry Frontmatter Extension

Add optional `index_line` field to skill frontmatter.

```yaml
---
kind: skill
key: brownfield-audit
title: Brownfield Audit
summary: Inventory current Odin behavior before proposing or changing architecture.
index_line: Audit existing code before architecture changes
status: active
version: "1.0.0"
enabled: true
strictness: rigid
tags: [audit, architecture]
applies_to: [architecture, migration]
---
```

Validation rules:
- `index_line` is optional.
- If present, must be <= 120 characters.
- If absent, `summary` is used for the index.

### 3. Intake Lifecycle Integration

Modify intake processing in `internal/app/lifecycle/run.go`:

After classifier tags intake as `skill_candidate`:

1. Load task text from intake `SourceEnvelope.Body` or `Subject`.
2. Build `router.MatchRequest` with task and context (actor, scope, project).
3. Call `router.Match()`.
4. Map result to intake status:
   - High confidence — `completed_via_skill` (after skill invocation).
   - Medium confidence — `skill_match_pending_review`.
   - Low confidence — `needs_clarification`.
5. Emit audit events:
   - `skill_router.matched` with skill key, confidence, reasoning.
   - `skill_router.review_required` with confidence.
   - `skill_router.fallback` with reason.

**Medium-confidence review queue item:**
- Action: `execute_skill` with payload `{skill_key, structured_input}`.
- User can `accept` (invoke skill), `reject` (fall back to clarification), or `archive`.

### 4. Operator Commands

- `odin do "<task>"` — Direct operator command.
  - Creates transient intake item for audit trail only.
  - Runs router match — execute or review queue.
  - Prints result or review queue reference.
- `odin skills index` — Dump compact index for debugging.
- `odin skills index --refresh` — Force index reload.

### 5. Prompt Template

System prompt:

```
You are a skill router for odin-os. Your job is to match a user's task to the
best available skill and extract structured input.

Rules:
- Select exactly one skill. If no skill fits, return confidence 0.0.
- Extract structured input that conforms to the skill's input schema.
- Be conservative: low confidence is better than a wrong match.
- Respond only with valid JSON matching the provided schema.
```

User prompt:

```
Available skills:
- key: brownfield-audit
  index_line: Audit existing code before architecture changes
- key: architecture-plan
  index_line: Produce incremental architecture plans grounded in current seams
[...]

Task: I want to refactor the executor package

Skill input schema for best match:
{"type":"object","properties":{"request":{"type":"string"}}}

Respond with JSON:
{
  "skill_key": "string",
  "confidence": 0.0-1.0,
  "structured_input": { ... },
  "reasoning": "string"
}
```

## Error Handling

| Failure | Behavior |
|---|---|
| LLM call fails (after retries) | Fall back to `needs_clarification`. Emit `skill_router.llm_failed`. |
| LLM returns invalid JSON | Retry once with stricter prompt. If still invalid, fall back. |
| Matched skill disabled or missing | Fall back to `needs_clarification`. Emit `skill_router.invalid_match`. |
| Structured input schema mismatch | Downgrade to medium confidence (review queue). User can fix input. |
| Empty skill index | Fall back to existing intake routing. Emit `skill_router.empty_index`. |

## Testing Strategy

- **Unit tests:** Mock `SkillsLister` and `LLMProvider`. Test all confidence
  boundaries, strictness overrides, and fallback paths.
- **Integration tests:** Load real registry snapshot, match against sample tasks,
  verify skill invocation end-to-end.
- **Prompt regression:** Golden files for expected prompts given specific tasks
  and indexes. Fail if prompt changes unexpectedly.
- **Confidence boundary tests:** Exact behavior at 0.599, 0.600, 0.849, 0.850.

## Security Considerations

- The router itself is read-only (no mutations). All mutating skill invocations
  still flow through existing policy gates and mutation authorization.
- LLM prompt does not include sensitive data (user memory, secrets, etc.).
- Router audit events include confidence and reasoning for traceability.

## Out of Scope (v2+)

- Multi-skill chaining or composite task decomposition.
- Embedding-based similarity pre-filtering.
- Semantic skill search (`odin skills search "<query>"`).
- Real-time streaming of skill execution output.
- Automatic skill creation from execution history.
- User memory integration for personalized routing.

## Migration Path

1. Implement `internal/core/router/` service.
2. Add `index_line` to skill frontmatter (optional, no breaking change).
3. Wire router into intake lifecycle behind a feature flag.
4. Add `odin do` CLI command.
5. Validate with real tasks, tune confidence thresholds.
6. Remove feature flag, make default behavior.
