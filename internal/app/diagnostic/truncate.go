// Package diagnostic limits diagnostic text without splitting UTF-8 characters.
package diagnostic

import (
	"unicode/utf8"
)

func Truncate(value string, budget int) (string, bool) {
	if value == "" || len(value) <= budget {
		return value, false
	}
	const marker = "[truncated]"
	if budget <= len(marker) {
		return marker, true
	}
	limit := budget - len(marker)
	for limit > 0 && !utf8.ValidString(value[:limit]) {
		limit--
	}
	return value[:limit] + marker, true
}
