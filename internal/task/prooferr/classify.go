// Package prooferr preserves independent failures while withholding
// decisions that depend on a failed durability proof.
package prooferr

import (
	"errors"
	"io/fs"
	"syscall"
)

// ErrUncertainDurability withholds authority until the owning directory
// has been proven durable. It is shared by every record family.
var ErrUncertainDurability = errors.New("uncertain durability: post-link directory barrier failed; destination preserved without authority")

// DurabilityVerdict marks a decision whose identity requires a successful
// durability proof. Owners of typed refusals implement it on the refusal
// itself, so an independent cause beneath the refusal remains available.
type DurabilityVerdict interface {
	error
	DurabilityVerdict()
}

type verdict struct{ message string }

func (e *verdict) Error() string    { return e.message }
func (*verdict) DurabilityVerdict() {}

// NewVerdict returns a distinct, comparable sentinel with no hidden cause.
func NewVerdict(message string) DurabilityVerdict { return &verdict{message} }

type recordObservationError struct{ error }

func (e recordObservationError) Unwrap() error { return e.error }
func (recordObservationError) observedRecord() {}

// RecordObservation identifies a disputed record readback. Absence and a
// symlink refusal here are provisional. The same errors from a barrier or
// an external source describe independent failures and must not be tagged.
func RecordObservation(err error) error {
	if err == nil {
		return nil
	}
	return recordObservationError{err}
}

// JoinOutcome composes an operation's causes, including late cleanup. Once
// any proof fails, retain the original diagnostic and only nondisputed causes.
// A transaction still selects its own independent branches before this step.
func JoinOutcome(errs ...error) error {
	var first error
	for _, err := range errs {
		if err == nil {
			continue
		}
		if first != nil {
			first = errors.Join(errs...)
			break
		}
		first = err
	}
	if !errors.Is(first, ErrUncertainDurability) {
		return first
	}
	projected, _ := projectOutcome(first, false)
	if !errors.Is(projected, ErrUncertainDurability) {
		// A wrapper may supply uncertainty through Is while its only
		// unwrapped cause is a disputed observation.
		return &outcomeDiagnosticError{text: first.Error(), causes: []error{errors.Join(ErrUncertainDurability, projected)}}
	}
	return projected
}

// SeparateCleanup keeps a cleanup failure on its own channel when a caller
// can later prove a matching winner. Only the original publication verdict is
// then resolved. The cleanup cause still follows the same projection rules.
func SeparateCleanup(cleanup, publication error) (error, error) {
	if cleanup != nil && errors.Is(publication, ErrUncertainDurability) {
		cleanup, _ = projectOutcome(cleanup, false)
	}
	return cleanup, publication
}

// A cleanup owner opts in to projecting its exact handle, never the
// classifications on its original cause. Unwrap exposes only proven causes.
type cleanupProjection interface {
	AsCleanup(target any) bool
}

// HasCleanup reports whether an error retains a cleanup projection, including
// one preserved inside a diagnostic after a failed proof.
func HasCleanup(err error) bool {
	var owner cleanupProjection
	return errors.As(err, &owner)
}

type outcomeDiagnosticError struct {
	owner  cleanupProjection
	text   string
	causes []error
}

func (e *outcomeDiagnosticError) Error() string   { return e.text }
func (e *outcomeDiagnosticError) Unwrap() []error { return e.causes }

func (e *outcomeDiagnosticError) As(target any) bool {
	return e.owner != nil && e.owner.AsCleanup(target)
}

// Inspect each node directly. Searching its descendants for a marker would
// discard unrelated siblings. Retain whole unaffected subtrees, including
// native types and marks owned by the transaction.
func projectOutcome(err error, disputed bool) (error, bool) {
	_, observed := err.(interface{ observedRecord() })
	disputed = disputed || observed
	_, protected := err.(interface{ DurabilityVerdict() })
	children := outcomeChildren(err)
	if len(children) == 0 && (protected || disputed && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ELOOP))) {
		return nil, true
	}
	var kept []error
	changed := protected
	for _, child := range children {
		cause, reduced := projectOutcome(child, disputed)
		changed = changed || reduced
		if cause != nil {
			kept = append(kept, cause)
		}
	}
	if !changed {
		return err, false
	}
	owner, retained := err.(cleanupProjection)
	if len(kept) == 0 && !retained {
		return nil, true
	}
	return &outcomeDiagnosticError{text: err.Error(), causes: kept, owner: owner}, true
}

func outcomeChildren(err error) []error {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		return joined.Unwrap()
	}
	if child := errors.Unwrap(err); child != nil {
		return []error{child}
	}
	return nil
}

// Classify attaches a protected class to the causes of a refusal or verdict
// unless a cause carries ErrUncertainDurability: a failed proof keeps its own
// class. Independent causes survive even inside a disputed classification.
// The class stays a cause for AllErrorCauses; ExplainsBelowClasses skips it.
func Classify(class error, causes ...error) error {
	cause := JoinOutcome(causes...)
	if cause == nil {
		return class
	}
	if errors.Is(cause, ErrUncertainDurability) {
		return cause
	}
	return &classJoinError{class: class, cause: cause}
}

// classJoinError is what Classify returns. It remembers which of its two causes is
// only the class, which a plain join of both would forget.
type classJoinError struct{ class, cause error }

func (e *classJoinError) Error() string   { return e.class.Error() + "\n" + e.cause.Error() }
func (e *classJoinError) Unwrap() []error { return []error{e.class, e.cause} }

// DecisionIs reports whether err may be acted on as class. An error that
// carries ErrUncertainDurability is never decided as another class: its
// proof failed, so the class it also carries is not established.
func DecisionIs(err, class error) bool {
	return !errors.Is(err, ErrUncertainDurability) && errors.Is(err, class)
}

// classifiedError is its cause, which also matches a class.
type classifiedError struct{ class, cause error }

// WithClass returns cause as an error that also matches class. The class is no
// cause of its own: a reader of every leaf finds only the cause, where Classify
// and a second %w show a class that could be another fault. A DurabilityVerdict
// needs Classify instead, which a failed proof beside it can take back.
func WithClass(class, cause error) error { return &classifiedError{class: class, cause: cause} }

func (e *classifiedError) Error() string        { return e.class.Error() + ": " + e.cause.Error() }
func (e *classifiedError) Unwrap() error        { return e.cause }
func (e *classifiedError) Is(target error) bool { return errors.Is(e.class, target) }
