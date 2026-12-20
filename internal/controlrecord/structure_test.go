package controlrecord

import (
	"errors"
	"testing"
)

func TestValidateJSONStructure_Edges(t *testing.T) {
	// 1. null
	if err := ValidateJSONStructure([]byte("null")); err == nil {
		t.Errorf("expected error for 'null', got nil")
	}

	// 2. empty
	if err := ValidateJSONStructure([]byte("   ")); err == nil {
		t.Errorf("expected error for empty data, got nil")
	}

	// 3. case-folded duplicate keys
	aliased := []byte(`{"schema_version":1,"Schema_Version":2}`)
	if err := ValidateJSONStructure(aliased); !errors.Is(err, ErrDuplicateKey) {
		t.Errorf("expected ErrDuplicateKey for case-folded alias, got: %v", err)
	}

	// 4. primitive root
	if err := ValidateJSONStructure([]byte("12345")); err == nil {
		t.Errorf("expected error for primitive number, got nil")
	}
	if err := ValidateJSONStructure([]byte(`"string"`)); err == nil {
		t.Errorf("expected error for primitive string, got nil")
	}
}
