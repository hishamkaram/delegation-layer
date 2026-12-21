// Package fieldfault identifies malformed provider evidence without including its payload.
package fieldfault

import "fmt"

// FieldError is a syntax or relevant-field error, never a provider payload excerpt.
type FieldError struct {
	Code   string
	Offset int64
	Field  string
}

func (e *FieldError) Error() string { return fmt.Sprintf("%s at byte %d", e.Code, e.Offset) }
