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

	prompt := s.buildPrompt(req, idx)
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
	if err := json.Unmarshal(resp.Body, &raw); err != nil {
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

	s.mu.RLock()
	skillStrictness := s.strictness[raw.SkillKey]
	s.mu.RUnlock()

	if req.ForceConfirm {
		confidence = min(confidence, s.Config.MediumConfidenceThreshold)
	} else if strings.ToLower(skillStrictness) == "rigid" {
		confidence = min(confidence, s.Config.MediumConfidenceThreshold)
	}

	return MatchResult{
		SkillKey:         raw.SkillKey,
		Confidence:       confidence,
		StructuredInput:  raw.StructuredInput,
		Reasoning:        raw.Reasoning,
		MatchedIndexLine: entry.IndexLine,
	}, nil
}

func (s *Service) buildPrompt(req MatchRequest, index []IndexEntry) Prompt {
	var sb strings.Builder
	sb.WriteString("Available skills:\n")
	for _, entry := range index {
		sb.WriteString(fmt.Sprintf("- %s: %s\n", entry.Key, entry.IndexLine))
	}
	sb.WriteString(fmt.Sprintf("\nTask: %s\n", req.Task))
	if len(req.Context) > 0 {
		sb.WriteString(fmt.Sprintf("Context: %v\n", req.Context))
	}
	sb.WriteString("\nRespond with JSON containing: skill_key, confidence (0.0-1.0), structured_input, reasoning.\n")

	return Prompt{
		System: "You are a skill router. Select the best matching skill for the given task.",
		User:   sb.String(),
	}
}
