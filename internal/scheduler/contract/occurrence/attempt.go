package occurrence

import (
	"errors"
	"unicode"
	"unicode/utf8"
)

// AttemptFailure is immutable, public-safe admission evidence. It never proves
// absence, closure, or permission to retry the claimed occurrence.
type AttemptFailure struct {
	Code       string `json:"code"`
	Stage      string `json:"stage"`
	NextAction string `json:"next_action"`
	Message    string `json:"message"`
}

func ValidateAttempt(f AttemptFailure) error {
	for _, value := range []string{f.Code, f.NextAction} {
		if err := validateCode("attempt code", value); err != nil {
			return err
		}
	}
	if f.Stage == "" || len(f.Stage) > 128 || !utf8.ValidString(f.Stage) {
		return errors.New("invalid attempt stage")
	}
	for _, r := range f.Stage {
		if !unicode.IsLower(r) && r != '-' && r != '_' {
			return errors.New("invalid attempt stage")
		}
	}
	if f.Message == "" || len(f.Message) > 512 || !utf8.ValidString(f.Message) {
		return errors.New("invalid attempt message")
	}
	for _, r := range f.Message {
		if unicode.IsControl(r) {
			return errors.New("attempt message contains control character")
		}
	}
	return nil
}
