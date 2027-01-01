package prooferr

import (
	"context"
	"errors"
	"reflect"
)

// AllErrorCauses reports whether every leaf of a nonempty error tree matches
// the caller's predicate. Nil errors and joins without causes never match.
func AllErrorCauses(err error, leaf func(error) bool) bool {
	return allCauses(err, false, leaf)
}

// allCauses walks the tree. Below classes, it leaves out a class that Classify
// put beside a cause.
func allCauses(err error, belowClasses bool, leaf func(error) bool) bool {
	if err == nil {
		return false
	}
	if classed, ok := err.(*classJoinError); ok && belowClasses { //nolint:errorlint // exact node identity; this traversal unwraps by itself
		return allCauses(classed.cause, belowClasses, leaf)
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		causes := joined.Unwrap()
		if len(causes) == 0 {
			return false
		}
		for _, cause := range causes {
			if !allCauses(cause, belowClasses, leaf) {
				return false
			}
		}
		return true
	}
	if cause := errors.Unwrap(err); cause != nil {
		return allCauses(cause, belowClasses, leaf)
	}
	return leaf(err)
}

// Explains reports whether part accounts for the whole error. A fault joined
// beside part, such as a failed close, makes it false.
func Explains(part, whole error) bool {
	return AllErrorCauses(whole, func(cause error) bool { return errors.Is(part, cause) })
}

// ExplainsBelowClasses is Explains for a cause that several readers classify on
// its way up. The classes say how the readers took it, not that more is wrong.
// Only a class that Classify put beside its cause is skipped; one that stands
// alone still counts.
func ExplainsBelowClasses(part, whole error) bool {
	return allCauses(whole, true, func(cause error) bool { return errors.Is(part, cause) })
}

// ContextInterruptionOnly reports whether every leaf cause of err is a context
// cancellation or deadline. Such an operation ended before it completed, so the
// error is not evidence about the observed subject. Any concrete cause makes it
// false. It inspects leaf causes only: a boundary whose wrappers retain cleanup
// ownership must classify that ownership before calling it.
func ContextInterruptionOnly(err error) bool {
	return AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded)
	})
}

// AnyErrorNode reports whether a node in the error tree matches the predicate.
// Wrappers are visited before their causes because wrappers can retain owners.
// Nil errors never match; a successful match stops traversal.
func AnyErrorNode(err error, match func(error) bool) bool {
	if err == nil {
		return false
	}
	if match(err) {
		return true
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, cause := range joined.Unwrap() {
			if AnyErrorNode(cause, match) {
				return true
			}
		}
		return false
	}
	return AnyErrorNode(errors.Unwrap(err), match)
}

// ExactCause compares a single error value without matching aliases supplied by Is.
func ExactCause(cause, expected error) bool {
	left, right := reflect.ValueOf(cause), reflect.ValueOf(expected)
	return left.IsValid() && right.IsValid() && left.Comparable() && right.Comparable() && left.Type() == right.Type() && left.Equal(right)
}
