package diagnostic

import (
	"errors"
	"strings"
	"testing"
)

func TestOutputDiagnosticValidationIsBoundedAndControlFree(t *testing.T) {
	valid := OutputDiagnostic{Code: "missing_field", Message: "required field was not observed", Field: "result.text", Event: 3, Offset: 12}
	if err := ValidateOutputDiagnostic(valid); err != nil {
		t.Fatal(err)
	}
	for _, diagnostic := range []OutputDiagnostic{
		{Code: "", Message: "message"},
		{Code: "code", Message: "\nsecret"},
		{Code: "code", Message: strings.Repeat("x", MaxDiagnosticMessageBytes+1)},
		{Code: "code", Message: "message", Field: " "},
		{Code: "code", Message: "message", Offset: -1},
	} {
		if err := ValidateOutputDiagnostic(diagnostic); !errors.Is(err, ErrInvalidDiagnostic) {
			t.Fatalf("diagnostic %+v accepted with %v", diagnostic, err)
		}
	}
	tooMany := make([]OutputDiagnostic, MaxOutputDiagnostics+1)
	for i := range tooMany {
		tooMany[i] = valid
	}
	if err := ValidateOutputDiagnostics(tooMany); !errors.Is(err, ErrInvalidDiagnostic) {
		t.Fatalf("diagnostic list bound was not enforced: %v", err)
	}
}
