// Package prooferr is the fixture's proof decision owner.
package prooferr

import "errors"

var ErrUncertainDurability = errors.New("uncertain durability")

// Classify attaches class unless a cause carries uncertainty.
func Classify(class error, causes ...error) error {
	cause := errors.Join(causes...)
	if cause == nil {
		return class
	}
	if errors.Is(cause, ErrUncertainDurability) {
		return cause
	}
	return errors.Join(class, cause)
}

// DecisionIs decides class only without uncertainty.
func DecisionIs(err, class error) bool {
	return !errors.Is(err, ErrUncertainDurability) && errors.Is(err, class)
}

// AllErrorCauses reports whether leaf holds for every leaf cause of err.
func AllErrorCauses(err error, leaf func(error) bool) bool {
	if err == nil {
		return false
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, cause := range joined.Unwrap() {
			if !AllErrorCauses(cause, leaf) {
				return false
			}
		}
		return true
	}
	if cause := errors.Unwrap(err); cause != nil {
		return AllErrorCauses(cause, leaf)
	}
	return leaf(err)
}

type DurabilityVerdict interface {
	error
	DurabilityVerdict()
}

type Verdict struct{ Message string }

func (v Verdict) Error() string    { return v.Message }
func (Verdict) DurabilityVerdict() {}

func NewVerdict(message string) DurabilityVerdict { return &Verdict{Message: message} }

// JoinOutcome stands in for the owner composing a verdict with sibling errors.
func JoinOutcome(causes ...error) error { return errors.Join(causes...) }

func RecordObservation(err error) error { return err }
