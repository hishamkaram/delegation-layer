// Package choice owns options whose answer is a value and not their label.
package choice

import (
	"errors"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/task/recordtext"
)

var (
	ErrInvalid = errors.New("choices need a label and a unique value")
	// ErrLabel refuses a label sent as the answer. A provider that receives a
	// label it does not know can treat the question as skipped.
	ErrLabel = errors.New("answer is a choice's label; send its value")
	// ErrValuesNotShown refuses an answer from a caller that saw only labels.
	ErrValuesNotShown = errors.New("options have values this caller was not shown; answer with the Delegate CLI")
)

// Choice is one option. Label is shown to a person; Value is the answer.
type Choice struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

func Validate(choices []Choice) error {
	seen := make(map[string]bool, len(choices))
	for _, option := range choices {
		if !recordtext.Nonblank(option.Label) || !utf8.ValidString(option.Label) || !recordtext.Nonblank(option.Value) || !utf8.ValidString(option.Value) || seen[option.Value] {
			return ErrInvalid
		}
		seen[option.Value] = true
	}
	return nil
}

// Match reports whether the answer is one of the values. One option's label may
// equal another's value, so a value always wins over a label.
func Match(choices []Choice, answer string) (bool, error) {
	label := false
	for _, option := range choices {
		if option.Value == answer {
			return true, nil
		}
		label = label || option.Label == answer
	}
	if label {
		return false, ErrLabel
	}
	return false, nil
}

// Labels lists the labels in order.
func Labels(choices []Choice) []string {
	labels := make([]string, len(choices))
	for index, option := range choices {
		labels[index] = option.Label
	}
	return labels
}
