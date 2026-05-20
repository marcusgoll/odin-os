package router

import (
	"strings"
	"testing"
)

func TestBuildPromptIncludesAllSkills(t *testing.T) {
	index := []IndexEntry{
		{Key: "brownfield-audit", IndexLine: "Audit existing code before architecture changes"},
		{Key: "architecture-plan", IndexLine: "Produce incremental architecture plans"},
	}
	prompt := buildPrompt(index, "refactor the executor package")
	if !strings.Contains(prompt.User, "brownfield-audit") {
		t.Error("prompt missing brownfield-audit")
	}
	if !strings.Contains(prompt.User, "architecture-plan") {
		t.Error("prompt missing architecture-plan")
	}
	if !strings.Contains(prompt.User, "refactor the executor package") {
		t.Error("prompt missing task text")
	}
	if !strings.Contains(prompt.User, "skill_key") {
		t.Error("prompt missing response schema")
	}
}

func TestBuildPromptEmptyIndex(t *testing.T) {
	prompt := buildPrompt([]IndexEntry{}, "do something")
	if !strings.Contains(prompt.User, "Available skills:") {
		t.Error("prompt missing skills section")
	}
	if !strings.Contains(prompt.User, "do something") {
		t.Error("prompt missing task")
	}
}

func TestBuildPromptSystemMessage(t *testing.T) {
	prompt := buildPrompt([]IndexEntry{{Key: "test", IndexLine: "Test"}}, "test task")
	if prompt.System != "You are a skill router for odin-os." {
		t.Errorf("System = %q, want %q", prompt.System, "You are a skill router for odin-os.")
	}
}
