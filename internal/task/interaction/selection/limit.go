// Package selection owns how many answers one question takes.
package selection

import "errors"

var (
	// ErrInvalid refuses a question whose limits no answer could meet.
	ErrInvalid = errors.New("choice limits do not fit the question")
	// ErrMismatch refuses answers that leave out a required question, name an
	// unknown one, or do not fit the question they name.
	ErrMismatch = errors.New("answers do not match the questions")
)

// Limit bounds the answers of a question that takes several. Zero is no bound.
type Limit struct {
	Min, Max int
}

// Validate reports whether an answer can meet the limit. The provider may allow
// more answers than it offers.
func (l Limit) Validate(multiple, freeText bool, offered int) error {
	switch {
	case l == Limit{}:
		return nil
	case !multiple, l.Min < 0, l.Max < 0:
		return ErrInvalid
	case l.Max > 0 && l.Min > l.Max:
		return ErrInvalid
	case !freeText && l.Min > offered:
		return ErrInvalid
	default:
		return nil
	}
}

// Allows reports whether a question takes this many answers.
func (l Limit) Allows(multiple bool, count int) bool {
	if !multiple {
		return count == 1
	}
	return count > 0 && count >= l.Min && (l.Max == 0 || count <= l.Max)
}
