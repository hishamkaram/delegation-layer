// Package dismissal owns how a person ends a question without answering it.
package dismissal

import "errors"

const (
	// Decline refuses to answer.
	Decline = "decline"
	// Cancel closes the question without a decision.
	Cancel = "cancel"
)

var (
	ErrInvalid = errors.New("a dismissed question is declined or cancelled and has no answers")
	// ErrNotDismissible refuses to end a question whose provider only takes an answer.
	ErrNotDismissible = errors.New("this question cannot be declined or cancelled; answer it")
)

// Validate checks an action against the request it ends.
func Validate(action string, dismissible bool, answers int) error {
	if (action != Decline && action != Cancel) || answers != 0 {
		return ErrInvalid
	}
	if !dismissible {
		return ErrNotDismissible
	}
	return nil
}
