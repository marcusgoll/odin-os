package router

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

type Service struct {
	SkillsLister func(context.Context) ([]SkillSummary, error)
	LLMProvider  func(context.Context, Prompt) (LLMResponse, error)
	Config       Config

	mu         sync.RWMutex
	index      []IndexEntry
	strictness map[string]string
}

func (s *Service) RefreshIndex(ctx context.Context) error {
	skills, err := s.SkillsLister(ctx)
	if err != nil {
		return err
	}

	entries := make([]IndexEntry, 0, len(skills))
	strictness := make(map[string]string, len(skills))
	for _, skill := range skills {
		if !skill.Enabled {
			continue
		}
		indexLine := skill.IndexLine
		if indexLine == "" {
			indexLine = skill.Summary
		}
		entries = append(entries, IndexEntry{
			Key:       skill.Key,
			IndexLine: indexLine,
			Tags:      skill.Tags,
			AppliesTo: skill.AppliesTo,
		})
		strictness[skill.Key] = skill.Strictness
	}

	s.mu.Lock()
	s.index = entries
	s.strictness = strictness
	s.mu.Unlock()
	return nil
}

func (s *Service) Match(ctx context.Context, req MatchRequest) (MatchResult, error) {
	s.mu.RLock()
	idx := s.index
	s.mu.RUnlock()

	if len(idx) == 0 {
		if err := s.RefreshIndex(ctx); err != nil {
			return MatchResult{
				Confidence: 0.0,
				Reasoning:  fmt.Sprintf("refresh error: %v", err),
			}, nil
		}
		s.mu.RLock()
		idx = s.index
		s.mu.RUnlock()
	}

	if len(idx) == 0 {
		return MatchResult{
			Confidence: 0.0,
			Reasoning:  "no skills in index",
		}, nil
	}

	prompt := buildPrompt(idx, req.Task)
	if s.LLMProvider == nil {
		return MatchResult{
			Confidence: 0.0,
			Reasoning:  "llm provider not configured",
		}, nil
	}
	resp, err := s.LLMProvider(ctx, prompt)
	if err != nil {
		return MatchResult{
			Confidence: 0.0,
			Reasoning:  fmt.Sprintf("llm error: %v", err),
		}, nil
	}

	var raw struct {
		SkillKey        string         `json:"skill_key"`
		Confidence      float64        `json:"confidence"`
		StructuredInput map[string]any `json:"structured_input"`
		Reasoning       string         `json:"reasoning"`
	}
	body := extractJSONFromMarkdown(string(resp.Body))
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		return MatchResult{
			Confidence: 0.0,
			Reasoning:  fmt.Sprintf("unmarshal error: %v", err),
		}, nil
	}

	var entry *IndexEntry
	for i := range idx {
		if idx[i].Key == raw.SkillKey {
			entry = &idx[i]
			break
		}
	}
	if entry == nil {
		return MatchResult{
			Confidence: 0.0,
			Reasoning:  fmt.Sprintf("unknown skill key: %s", raw.SkillKey),
		}, nil
	}

	confidence := raw.Confidence
	if confidence < 0 {
		confidence = 0
	}
	if confidence > 1 {
		confidence = 1
	}

	s.mu.RLock()
	skillStrictness := s.strictness[raw.SkillKey]
	s.mu.RUnlock()

	if req.ForceConfirm {
		confidence = min(confidence, s.Config.MediumConfidenceThreshold)
	} else {
		switch strings.ToLower(skillStrictness) {
		case "rigid":
			confidence = min(confidence, s.Config.MediumConfidenceThreshold)
		case "review":
			confidence = min(confidence, s.Config.HighConfidenceThreshold)
		}
	}

	return MatchResult{
		SkillKey:         raw.SkillKey,
		Confidence:       confidence,
		StructuredInput:  raw.StructuredInput,
		Reasoning:        raw.Reasoning,
		MatchedIndexLine: entry.IndexLine,
	}, nil
}

// extractJSONFromMarkdown strips markdown code fences and returns the raw JSON
// content. If no fenced block is found, the original text is returned trimmed.
func extractJSONFromMarkdown(text string) string {
	text = strings.TrimSpace(text)

	// Look for ```json ... ``` or ``` ... ```
	start := strings.Index(text, "```")
	if start == -1 {
		return text
	}

	// Skip past the opening fence (including optional language tag)
	rest := text[start+3:]
	rest = strings.TrimLeft(rest, " \t")
	if idx := strings.IndexFunc(rest, func(r rune) bool { return r == '\n' || r == '\r' }); idx != -1 {
		rest = rest[idx:]
	}
	rest = strings.TrimLeft(rest, "\n\r")

	end := strings.Index(rest, "```")
	if end == -1 {
		return text
	}

	return strings.TrimSpace(rest[:end])
}

func (s *Service) Index() []IndexEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]IndexEntry, len(s.index))
	for i, e := range s.index {
		out[i] = IndexEntry{
			Key:       e.Key,
			IndexLine: e.IndexLine,
			Tags:      append([]string(nil), e.Tags...),
			AppliesTo: append([]string(nil), e.AppliesTo...),
		}
	}
	return out
}
