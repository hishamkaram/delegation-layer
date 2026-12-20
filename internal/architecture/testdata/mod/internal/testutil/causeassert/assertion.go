package causeassert

import (
	"errors"
	"testing"
)

func Require(t *testing.T, got, want error) {
	if !errors.Is(got, want) {
		t.Error("missing cause")
	}
}

func Decide(t *testing.T, got, want error) bool { // want "ownership/assertion raw cause assertion must take *testing.T and return no value"
	return errors.Is(got, want)
}

func Unbound(got, want error) { // want "ownership/assertion raw cause assertion must take *testing.T and return no value"
	if !errors.Is(got, want) {
		panic("missing cause")
	}
}
