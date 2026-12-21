package help

import (
	"strings"
)

// ContainsCLIFlag reports whether a help stream advertises one complete flag
// token. It deliberately accepts output from either stdout or stderr because
// CLIs differ in where they print help diagnostics.
func ContainsCLIFlag(output []byte, flag string) bool {
	if flag == "" {
		return false
	}
	text := string(output)
	for offset := 0; offset < len(text); {
		index := strings.Index(text[offset:], flag)
		if index < 0 {
			return false
		}
		index += offset
		end := index + len(flag)
		if (index == 0 || !isCLIFlagRune(text[index-1])) && (end == len(text) || !isCLIFlagRune(text[end])) {
			return true
		}
		offset = end
	}
	return false
}

func isCLIFlagRune(value byte) bool {
	return (value >= 'a' && value <= 'z') || (value >= 'A' && value <= 'Z') || (value >= '0' && value <= '9') || value == '-' || value == '_'
}
