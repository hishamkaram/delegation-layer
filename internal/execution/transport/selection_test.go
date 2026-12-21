package transport

import (
	"errors"
	"testing"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

func TestValidateProtocolSelectionCoversEveryCombination(t *testing.T) {
	for _, testCase := range []struct {
		interactive, protocol, interaction, valid bool
	}{
		{interactive: false, protocol: false, interaction: false, valid: true},
		{interactive: false, protocol: true, interaction: false, valid: true},
		{interactive: true, protocol: false, interaction: true, valid: true},
		{interactive: false, protocol: false, interaction: true},
		{interactive: false, protocol: true, interaction: true},
		{interactive: true, protocol: false, interaction: false},
		{interactive: true, protocol: true, interaction: false},
		{interactive: true, protocol: true, interaction: true},
	} {
		err := ValidateProtocolSelection(testCase.interactive, testCase.protocol, testCase.interaction)
		if testCase.valid && err != nil {
			t.Fatalf("valid selection %+v refused: %v", testCase, err)
		}
		if !testCase.valid && !errors.Is(err, taskinteraction.ErrInteractionUnavailable) {
			t.Fatalf("invalid selection %+v accepted: %v", testCase, err)
		}
	}
}
