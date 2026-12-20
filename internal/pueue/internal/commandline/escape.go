package commandline

import (
	"strings"
)

func Command(args ...string) string {
	escaped := make([]string, len(args))
	for i, arg := range args {
		escaped[i] = Escape(arg)
	}
	return strings.Join(escaped, " ")
}

func Escape(arg string) string {
	if arg == "" {
		return "''"
	}
	needsQuotes := false
	for _, r := range arg {
		if isSafeUnquotedPueueRune(r) {
			continue
		}
		needsQuotes = true
		break
	}
	if !needsQuotes {
		return arg
	}
	var quoted strings.Builder
	quoted.WriteByte('\'')
	for _, r := range arg {
		switch r {
		case '\'':
			quoted.WriteString("'\\''")
		case '!':
			quoted.WriteString("'\\!'")
		default:
			quoted.WriteRune(r)
		}
	}
	quoted.WriteByte('\'')
	return quoted.String()
}

func isSafeUnquotedPueueRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_/,.+=", r)
}
