// Package causeassert checks raw error chains without returning a decision.
package causeassert

import (
	"errors"
	"testing"
)

// Require checks the raw chain, including any verdict beside a failed proof.
// DecisionIs would mask exactly the defect these assertions must detect.
func Require(t *testing.T, label string, got, target error, more ...error) {
	t.Helper()
	for _, want := range append([]error{target}, more...) {
		if !errors.Is(got, want) {
			t.Fatalf("%s: %v does not carry %v", label, got, want)
		}
	}
}

func RequireAny(t *testing.T, label string, got, first, second error) {
	t.Helper()
	if !errors.Is(got, first) && !errors.Is(got, second) {
		t.Fatalf("%s: %v carries neither %v nor %v", label, got, first, second)
	}
}

func Reject(t *testing.T, label string, got, target error, more ...error) {
	t.Helper()
	for _, unwanted := range append([]error{target}, more...) {
		if errors.Is(got, unwanted) {
			t.Fatalf("%s: %v unexpectedly carries %v", label, got, unwanted)
		}
	}
}

// CheckAbsent reports every failure while allowing the caller to finish a
// fault sequence, including its proven retry.
func CheckAbsent(t *testing.T, label string, got, target error, more ...error) {
	t.Helper()
	for _, unwanted := range append([]error{target}, more...) {
		if errors.Is(got, unwanted) {
			t.Errorf("%s: %v unexpectedly carries %v", label, got, unwanted)
		}
	}
}
