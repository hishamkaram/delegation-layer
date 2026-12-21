package diagnostic

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// OutputDiagnostic values are control metadata, not a second provider
	// output channel. Keep every component bounded so a malformed provider
	// record cannot turn status or collect into an unbounded response.
	MaxOutputDiagnostics      = 32
	MaxDiagnosticCodeBytes    = 64
	MaxDiagnosticMessageBytes = 512
	MaxDiagnosticFieldBytes   = 128
)

var ErrInvalidDiagnostic = errors.New("invalid output diagnostic")

// OutputDiagnostic is a bounded, adapter-sanitized explanation of a rejected
// interpretation. It deliberately contains no provider-owned value or raw
// output fragment. Event and Offset identify a location in sealed evidence,
// when the adapter can provide one, without copying that evidence.
type OutputDiagnostic struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Field   string `json:"field,omitempty"`
	Event   uint64 `json:"event,omitempty"`
	Offset  int64  `json:"offset,omitempty"`
}

func ValidateOutputDiagnostic(diagnostic OutputDiagnostic) error {
	if !validDiagnosticText(diagnostic.Code, MaxDiagnosticCodeBytes, true) {
		return fmt.Errorf("%w: code", ErrInvalidDiagnostic)
	}
	if !validDiagnosticText(diagnostic.Message, MaxDiagnosticMessageBytes, true) {
		return fmt.Errorf("%w: message", ErrInvalidDiagnostic)
	}
	if diagnostic.Field != "" && !validDiagnosticText(diagnostic.Field, MaxDiagnosticFieldBytes, true) {
		return fmt.Errorf("%w: field", ErrInvalidDiagnostic)
	}
	if diagnostic.Offset < 0 {
		return fmt.Errorf("%w: negative offset", ErrInvalidDiagnostic)
	}
	return nil
}

func ValidateOutputDiagnostics(diagnostics []OutputDiagnostic) error {
	if len(diagnostics) > MaxOutputDiagnostics {
		return fmt.Errorf("%w: too many diagnostics", ErrInvalidDiagnostic)
	}
	for index, diagnostic := range diagnostics {
		if err := ValidateOutputDiagnostic(diagnostic); err != nil {
			return fmt.Errorf("%w at index %d: %w", ErrInvalidDiagnostic, index, err)
		}
	}
	return nil
}

func CloneOutputDiagnostics(diagnostics []OutputDiagnostic) []OutputDiagnostic {
	if diagnostics == nil {
		return nil
	}
	return append([]OutputDiagnostic(nil), diagnostics...)
}

func validDiagnosticText(value string, limit int, requireNonblank bool) bool {
	if len(value) == 0 || len(value) > limit || !utf8.ValidString(value) {
		return !requireNonblank && value == ""
	}
	if requireNonblank && strings.TrimSpace(value) == "" {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func Equal(a, b []OutputDiagnostic) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	return reflect.DeepEqual(a, b)
}
