package effort

import (
	"slices"
	"strings"
)

// ParseListedModelEfforts extracts effort choices only when help explicitly
// presents a choice list beside the requested flag. It does not infer a
// provider default or an effort vocabulary from prose.
func ParseListedModelEfforts(help []byte, flag string) ([]string, bool) {
	if flag == "" {
		return nil, false
	}
	lines := strings.Split(string(help), "\n")
	for lineIndex, line := range lines {
		lower := strings.ToLower(line)
		index := strings.Index(lower, strings.ToLower(flag))
		if index < 0 {
			continue
		}
		text := line[index+len(flag):]
		text = appendHelpContinuation(lines, lineIndex, text)
		if choices, listed := parseListedEffortText(text); listed {
			return choices, true
		}
	}
	return nil, false
}

func appendHelpContinuation(lines []string, index int, text string) string {
	for next := index + 1; next < len(lines); next++ {
		line := lines[next]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "-") || len(line) == len(strings.TrimLeft(line, " \t")) {
			break
		}
		text += " " + trimmed
	}
	return text
}

func parseListedEffortText(text string) ([]string, bool) {
	choiceText, listed := explicitEffortChoices(text)
	if !listed {
		choiceText, listed = bracketEffortChoices(text)
	}
	if !listed {
		return nil, false
	}
	choiceText = strings.TrimSpace(strings.TrimRight(choiceText, ".)]};"))
	if strings.EqualFold(choiceText, "none") || choiceText == "[]" || choiceText == "{}" {
		return []string{}, true
	}
	parts := strings.FieldsFunc(choiceText, func(r rune) bool {
		return r == ',' || r == '|' || r == ';'
	})
	choices := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" && !slices.Contains(choices, part) {
			choices = append(choices, part)
		}
	}
	if len(choices) == 0 {
		return nil, false
	}
	return choices, true
}

func explicitEffortChoices(text string) (string, bool) {
	lower := strings.ToLower(text)
	for _, marker := range []string{"choices:", "options:", "values:", "one of:", "level:"} {
		if index := strings.Index(lower, marker); index >= 0 {
			return text[index+len(marker):], true
		}
	}
	return "", false
}

func bracketEffortChoices(text string) (string, bool) {
	for _, bracket := range []struct {
		open, close rune
	}{{'(', ')'}, {'[', ']'}, {'{', '}'}} {
		start := strings.IndexRune(text, bracket.open)
		if start < 0 {
			continue
		}
		end := strings.IndexRune(text[start+1:], bracket.close)
		if end < 0 {
			continue
		}
		candidate := text[start+1 : start+1+end]
		if strings.ContainsAny(candidate, "|,") || strings.EqualFold(strings.TrimSpace(candidate), "none") {
			return candidate, true
		}
	}
	return "", false
}
