package result

import (
	"errors"
	"fmt"
	"testing"
)

// The description's restatement of the reported operation failure is
// dropped; every other fault, and another operation's or reason's failure,
// stays.
func TestWithoutRepeatedOperationFailureKeepsDistinctFaults(t *testing.T) {
	reported := OperationError{operationID: "a", reason: ForgetFailedReason}
	repeated := func() error { failure := reported; return &failure }
	errIndependent := errors.New("independent description fault")
	otherOperation := &OperationError{operationID: "b", reason: ForgetFailedReason}
	otherReason := &OperationError{operationID: "a", reason: RefHiddenReason}
	tests := map[string]struct {
		description error
		kept        []error
	}{
		"same failure":           {description: repeated()},
		"same failure wrapped":   {description: fmt.Errorf("describe: %w", repeated())},
		"same failure joined":    {description: errors.Join(repeated(), errIndependent), kept: []error{errIndependent}},
		"same failure nested":    {description: errors.Join(errors.Join(repeated(), errIndependent), otherReason), kept: []error{errIndependent, otherReason}},
		"other operation":        {description: otherOperation, kept: []error{otherOperation}},
		"other reason":           {description: otherReason, kept: []error{otherReason}},
		"independent fault only": {description: errIndependent, kept: []error{errIndependent}},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			got := WithoutRepeatedOperationFailure(test.description, errors.Join(repeated(), errors.New("action context")))
			requireOnlyKept(t, got, reported, test.kept)
		})
	}
	if got := WithoutRepeatedOperationFailure(repeated(), errIndependent); got == nil {
		t.Fatal("description failure dropped without a reported operation failure")
	}
}

func requireOnlyKept(t *testing.T, got error, reported OperationError, kept []error) {
	t.Helper()
	if len(kept) == 0 && got != nil {
		t.Fatalf("repeated failure kept: %v", got)
	}
	for _, want := range kept {
		if !errors.Is(got, want) {
			t.Fatalf("distinct fault %v dropped: %v", want, got)
		}
	}
	var failure *OperationError
	if errors.As(got, &failure) && *failure == reported {
		t.Fatalf("repeated failure kept beside other faults: %v", got)
	}
}

func TestFailedOperationNextActionNamesOnlyKnownRecoveries(t *testing.T) {
	for reason, want := range map[string]string{
		RefHiddenReason:            "inspect_owned_ref",
		RefAbsenceUnprovableReason: "upgrade_git",
		ForgetFailedReason:         "",
		"workspace_removal_failed": "",
		"":                         "",
	} {
		if got := FailedOperationNextAction(reason); got != want {
			t.Fatalf("next action for %q = %q, want %q", reason, got, want)
		}
	}
}
