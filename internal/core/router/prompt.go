package router

import (
	"fmt"
	"strings"
)

func buildPrompt(index []IndexEntry, task string) Prompt {
	var b strings.Builder
	b.WriteString("You are a skill router for odin-os. Your job is to match a user's task to the\n")
	b.WriteString("best available skill and extract structured input.\n\n")
	b.WriteString("Rules:\n")
	b.WriteString("- Select exactly one skill. If no skill fits, return confidence 0.0.\n")
	b.WriteString("- Extract structured input that conforms to the skill's input schema.\n")
	b.WriteString("- Be conservative: low confidence is better than a wrong match.\n")
	b.WriteString("- Respond only with valid JSON matching the provided schema.\n\n")
	b.WriteString("Available skills:\n")
	for _, entry := range index {
		line := strings.ReplaceAll(entry.IndexLine, "\n", " ")
		line = strings.ReplaceAll(line, "\r", " ")
		b.WriteString(fmt.Sprintf("- key: %s\n  index_line: %s\n", entry.Key, line))
	}
	b.WriteString(fmt.Sprintf("\nTask: %s\n\n", task))
	b.WriteString("Respond with JSON:\n")
	b.WriteString(`{"skill_key":"string","confidence":0.85,"structured_input":{},"reasoning":"string"}` + "\n")

	return Prompt{
		System: "You are a skill router for odin-os.",
		User:   b.String(),
	}
}
