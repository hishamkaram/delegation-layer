// Package reason bounds why a message was not delivered. The journal keeps room
// for one reason per message, so a longer one could not be recorded.
package reason

import (
	"encoding/json"
	"strings"
)

// MaxBytes counts the reason as JSON writes it, without the quotes.
const MaxBytes = 128

const cut = "…"

func Bound(text string) (string, error) {
	text = strings.ToValidUTF8(text, "\uFFFD")
	size, err := encodedSize(text)
	if err != nil || size <= MaxBytes {
		return text, err
	}
	used, end := len(cut), 0
	for _, character := range text {
		part := string(character)
		if size, err = encodedSize(part); err != nil {
			return "", err
		}
		if used+size > MaxBytes {
			break
		}
		used += size
		end += len(part)
	}
	return text[:end] + cut, nil
}

func encodedSize(text string) (int, error) {
	data, err := json.Marshal(text)
	return len(data) - len(`""`), err
}
