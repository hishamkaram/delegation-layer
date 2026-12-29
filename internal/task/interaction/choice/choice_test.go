package choice_test

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/interaction/choice"
)

func TestChoicesNeedALabelAndAUniqueValue(t *testing.T) {
	if err := choice.Validate([]choice.Choice{{Label: "Same", Value: "1"}, {Label: "Same", Value: "2"}}); err != nil {
		t.Fatalf("two values under one label: %v", err)
	}
	for name, choices := range map[string][]choice.Choice{
		"no label":        {{Value: "1"}},
		"blank value":     {{Label: "One", Value: " "}},
		"repeated value":  {{Label: "One", Value: "1"}, {Label: "Two", Value: "1"}},
		"unreadable text": {{Label: "\xff", Value: "1"}},
	} {
		if err := choice.Validate(choices); !errors.Is(err, choice.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestOnlyAValueAnswersAChoice(t *testing.T) {
	// The first label is the second value, so guessing would pick wrongly.
	choices := []choice.Choice{{Label: "fast", Value: "slow-id"}, {Label: "slow", Value: "fast"}}
	for _, test := range []struct {
		answer  string
		offered bool
		err     error
	}{
		{answer: "slow-id", offered: true},
		{answer: "fast", offered: true},
		{answer: "slow", err: choice.ErrLabel},
		{answer: "something else"},
	} {
		offered, err := choice.Match(choices, test.answer)
		if offered != test.offered || !errors.Is(err, test.err) {
			t.Errorf("Match(%q) = %t, %v", test.answer, offered, err)
		}
	}
}
