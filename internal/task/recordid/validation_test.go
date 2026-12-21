package recordid_test

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

func TestTaskIDValidation(t *testing.T) {
	validID, err := randomid.NewTaskID()
	if err != nil {
		t.Fatalf("unexpected error generating task ID: %v", err)
	}
	if err := recordid.ValidateTaskID(validID); err != nil {
		t.Errorf("expected valid ID %s, got error: %v", validID, err)
	}

	invalidCases := []string{
		"",
		"abc",
		"1234567890abcdef1234567890abcde",   // 31 chars
		"1234567890abcdef1234567890abcdef1", // 33 chars
		"1234567890ABCDEF1234567890ABCDEF",  // uppercase
		"../1234567890abcdef1234567890ab",   // path traversal
		"1234567890abcdef1234567890abcd-g",  // non-hex
	}
	for _, tc := range invalidCases {
		if err := recordid.ValidateTaskID(tc); !errors.Is(err, recordid.ErrInvalidTaskID) {
			t.Errorf("expected ErrInvalidTaskID for %q, got: %v", tc, err)
		}
	}
}

func TestRootIDValidation(t *testing.T) {
	validID, err := randomid.NewRootID()
	if err != nil {
		t.Fatalf("unexpected error generating root ID: %v", err)
	}
	if err := recordid.ValidateRootID(validID); err != nil {
		t.Errorf("expected valid root ID %s, got error: %v", validID, err)
	}
	if err := recordid.ValidateRootID("invalid"); !errors.Is(err, recordid.ErrInvalidRootID) {
		t.Errorf("expected ErrInvalidRootID, got: %v", err)
	}
}
