package router

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestMatchHighConfidence(t *testing.T) {
	service := &Service{
		SkillsLister: func(ctx context.Context) ([]SkillSummary, error) {
			return []SkillSummary{
				{Key: "skill.alpha", IndexLine: "Alpha skill", Enabled: true},
			}, nil
		},
		LLMProvider: func(ctx context.Context, p Prompt) (LLMResponse, error) {
			body, _ := json.Marshal(map[string]any{
				"skill_key":  "skill.alpha",
				"confidence": 0.92,
				"reasoning":  "strong match",
			})
			return LLMResponse{Body: body}, nil
		},
		Config: Config{
			HighConfidenceThreshold:   0.85,
			MediumConfidenceThreshold: 0.60,
		},
	}

	result, err := service.Match(context.Background(), MatchRequest{Task: "do alpha"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.SkillKey != "skill.alpha" {
		t.Errorf("SkillKey = %q, want %q", result.SkillKey, "skill.alpha")
	}
	if result.Confidence != 0.92 {
		t.Errorf("Confidence = %f, want 0.92", result.Confidence)
	}
}

func TestMatchRigidForcesMediumMinimum(t *testing.T) {
	service := &Service{
		SkillsLister: func(ctx context.Context) ([]SkillSummary, error) {
			return []SkillSummary{
				{Key: "skill.rigid", IndexLine: "Rigid skill", Strictness: "rigid", Enabled: true},
			}, nil
		},
		LLMProvider: func(ctx context.Context, p Prompt) (LLMResponse, error) {
			body, _ := json.Marshal(map[string]any{
				"skill_key":  "skill.rigid",
				"confidence": 0.95,
				"reasoning":  "very strong match",
			})
			return LLMResponse{Body: body}, nil
		},
		Config: Config{
			HighConfidenceThreshold:   0.85,
			MediumConfidenceThreshold: 0.60,
		},
	}

	result, err := service.Match(context.Background(), MatchRequest{Task: "do rigid"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.SkillKey != "skill.rigid" {
		t.Errorf("SkillKey = %q, want %q", result.SkillKey, "skill.rigid")
	}
	if result.Confidence != 0.60 {
		t.Errorf("Confidence = %f, want 0.60", result.Confidence)
	}
}

func TestMatchReviewLowersThreshold(t *testing.T) {
	service := &Service{
		SkillsLister: func(ctx context.Context) ([]SkillSummary, error) {
			return []SkillSummary{
				{Key: "skill.review", IndexLine: "Review skill", Strictness: "review", Enabled: true},
			}, nil
		},
		LLMProvider: func(ctx context.Context, p Prompt) (LLMResponse, error) {
			body, _ := json.Marshal(map[string]any{
				"skill_key":  "skill.review",
				"confidence": 0.55,
				"reasoning":  "moderate match",
			})
			return LLMResponse{Body: body}, nil
		},
		Config: Config{
			HighConfidenceThreshold:   0.85,
			MediumConfidenceThreshold: 0.60,
		},
	}

	result, err := service.Match(context.Background(), MatchRequest{Task: "do review"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.SkillKey != "skill.review" {
		t.Errorf("SkillKey = %q, want %q", result.SkillKey, "skill.review")
	}
	if result.Confidence != 0.55 {
		t.Errorf("Confidence = %f, want 0.55", result.Confidence)
	}
}

func TestMatchEmptyIndex(t *testing.T) {
	service := &Service{
		SkillsLister: func(ctx context.Context) ([]SkillSummary, error) {
			return []SkillSummary{}, nil
		},
		LLMProvider: func(ctx context.Context, p Prompt) (LLMResponse, error) {
			t.Fatal("LLMProvider should not be called")
			return LLMResponse{}, nil
		},
		Config: Config{
			HighConfidenceThreshold:   0.85,
			MediumConfidenceThreshold: 0.60,
		},
	}

	result, err := service.Match(context.Background(), MatchRequest{Task: "do something"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Confidence != 0.0 {
		t.Errorf("Confidence = %f, want 0.0", result.Confidence)
	}
	if result.Reasoning != "no skills in index" {
		t.Errorf("Reasoning = %q, want %q", result.Reasoning, "no skills in index")
	}
}

func TestMatchUnknownSkillKey(t *testing.T) {
	service := &Service{
		SkillsLister: func(ctx context.Context) ([]SkillSummary, error) {
			return []SkillSummary{
				{Key: "skill.known", IndexLine: "Known skill", Enabled: true},
			}, nil
		},
		LLMProvider: func(ctx context.Context, p Prompt) (LLMResponse, error) {
			body, _ := json.Marshal(map[string]any{
				"skill_key":  "skill.unknown",
				"confidence": 0.90,
				"reasoning":  "match",
			})
			return LLMResponse{Body: body}, nil
		},
		Config: Config{
			HighConfidenceThreshold:   0.85,
			MediumConfidenceThreshold: 0.60,
		},
	}

	result, err := service.Match(context.Background(), MatchRequest{Task: "do something"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Confidence != 0.0 {
		t.Errorf("Confidence = %f, want 0.0", result.Confidence)
	}
	wantReasoning := "unknown skill key: skill.unknown"
	if result.Reasoning != wantReasoning {
		t.Errorf("Reasoning = %q, want %q", result.Reasoning, wantReasoning)
	}
}

func TestMatchLLMError(t *testing.T) {
	service := &Service{
		SkillsLister: func(ctx context.Context) ([]SkillSummary, error) {
			return []SkillSummary{
				{Key: "skill.alpha", IndexLine: "Alpha skill", Enabled: true},
			}, nil
		},
		LLMProvider: func(ctx context.Context, p Prompt) (LLMResponse, error) {
			return LLMResponse{}, errors.New("model unavailable")
		},
		Config: Config{
			HighConfidenceThreshold:   0.85,
			MediumConfidenceThreshold: 0.60,
		},
	}

	result, err := service.Match(context.Background(), MatchRequest{Task: "do something"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Confidence != 0.0 {
		t.Errorf("Confidence = %f, want 0.0", result.Confidence)
	}
	wantReasoning := "llm error: model unavailable"
	if result.Reasoning != wantReasoning {
		t.Errorf("Reasoning = %q, want %q", result.Reasoning, wantReasoning)
	}
}

func TestRefreshIndexSkipsDisabled(t *testing.T) {
	service := &Service{
		SkillsLister: func(ctx context.Context) ([]SkillSummary, error) {
			return []SkillSummary{
				{Key: "skill.enabled", IndexLine: "Enabled", Enabled: true},
				{Key: "skill.disabled", IndexLine: "Disabled", Enabled: false},
			}, nil
		},
		Config: Config{},
	}

	if err := service.RefreshIndex(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(service.index) != 1 {
		t.Fatalf("expected 1 index entry, got %d", len(service.index))
	}
	if service.index[0].Key != "skill.enabled" {
		t.Errorf("Key = %q, want %q", service.index[0].Key, "skill.enabled")
	}
}

func TestRefreshIndexFallsBackToSummary(t *testing.T) {
	service := &Service{
		SkillsLister: func(ctx context.Context) ([]SkillSummary, error) {
			return []SkillSummary{
				{Key: "skill.empty", IndexLine: "", Summary: "Fallback summary", Enabled: true},
			}, nil
		},
		Config: Config{},
	}

	if err := service.RefreshIndex(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(service.index) != 1 {
		t.Fatalf("expected 1 index entry, got %d", len(service.index))
	}
	if service.index[0].IndexLine != "Fallback summary" {
		t.Errorf("IndexLine = %q, want %q", service.index[0].IndexLine, "Fallback summary")
	}
}

func TestMatchMarkdownWrappedJSON(t *testing.T) {
	service := &Service{
		SkillsLister: func(ctx context.Context) ([]SkillSummary, error) {
			return []SkillSummary{
				{Key: "skill.alpha", IndexLine: "Alpha skill", Enabled: true},
			}, nil
		},
		LLMProvider: func(ctx context.Context, p Prompt) (LLMResponse, error) {
			body := []byte("```json\n" + `{"skill_key":"skill.alpha","confidence":0.92,"reasoning":"strong match"}` + "\n```")
			return LLMResponse{Body: body}, nil
		},
		Config: Config{
			HighConfidenceThreshold:   0.85,
			MediumConfidenceThreshold: 0.60,
		},
	}

	result, err := service.Match(context.Background(), MatchRequest{Task: "do alpha"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.SkillKey != "skill.alpha" {
		t.Errorf("SkillKey = %q, want %q", result.SkillKey, "skill.alpha")
	}
	if result.Confidence != 0.92 {
		t.Errorf("Confidence = %f, want 0.92", result.Confidence)
	}
}

func TestMatchMarkdownWrappedJSONNoLang(t *testing.T) {
	service := &Service{
		SkillsLister: func(ctx context.Context) ([]SkillSummary, error) {
			return []SkillSummary{
				{Key: "skill.beta", IndexLine: "Beta skill", Enabled: true},
			}, nil
		},
		LLMProvider: func(ctx context.Context, p Prompt) (LLMResponse, error) {
			body := []byte("```\n" + `{"skill_key":"skill.beta","confidence":0.75,"reasoning":"decent match"}` + "\n```")
			return LLMResponse{Body: body}, nil
		},
		Config: Config{
			HighConfidenceThreshold:   0.85,
			MediumConfidenceThreshold: 0.60,
		},
	}

	result, err := service.Match(context.Background(), MatchRequest{Task: "do beta"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.SkillKey != "skill.beta" {
		t.Errorf("SkillKey = %q, want %q", result.SkillKey, "skill.beta")
	}
	if result.Confidence != 0.75 {
		t.Errorf("Confidence = %f, want 0.75", result.Confidence)
	}
}

func TestExtractJSONFromMarkdown(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "json code block",
			in:   "```json\n{\"a\":1}\n```",
			want: "{\"a\":1}",
		},
		{
			name: "no language tag",
			in:   "```\n{\"a\":1}\n```",
			want: "{\"a\":1}",
		},
		{
			name: "raw json no fences",
			in:   `{"a":1}`,
			want: `{"a":1}`,
		},
		{
			name: "leading whitespace then fences",
			in:   "  \n\n  ```json\n{\"a\":1}\n```\n",
			want: "{\"a\":1}",
		},
		{
			name: "text before fences",
			in:   "Here is the result:\n```json\n{\"a\":1}\n```",
			want: "{\"a\":1}",
		},
		{
			name: "no closing fence falls back",
			in:   "```json\n{\"a\":1}",
			want: "```json\n{\"a\":1}",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extractJSONFromMarkdown(tt.in)
			if got != tt.want {
				t.Errorf("extractJSONFromMarkdown(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}
