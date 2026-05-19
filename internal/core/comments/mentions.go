package comments

import (
	"regexp"
	"strings"
)

var mentionRe = regexp.MustCompile(`@([A-Za-z0-9_-]+)`)

func ParseMentions(body string) []string {
	cleaned := stripCodeFences(body)
	cleaned = stripInlineCode(cleaned)

	matches := mentionRe.FindAllStringSubmatch(cleaned, -1)
	seen := make(map[string]struct{})
	var out []string
	for _, m := range matches {
		key := strings.ToLower(m[1])
		if _, ok := seen[key]; !ok {
			seen[key] = struct{}{}
			out = append(out, key)
		}
	}
	return out
}

func stripCodeFences(s string) string {
	re := regexp.MustCompile("```[^`]*```")
	return re.ReplaceAllString(s, "")
}

func stripInlineCode(s string) string {
	re := regexp.MustCompile("`[^`]*`")
	return re.ReplaceAllString(s, "")
}
