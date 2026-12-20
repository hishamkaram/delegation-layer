//go:build linux || darwin

package census

import (
	"context"
	"testing"
)

func TestRequireConsecutiveEmptyCensusesUsesTwoFreshObservations(t *testing.T) {
	observations := 0
	empty, err := RequireConsecutiveEmpty(t.Context(), func(context.Context) (bool, error) {
		observations++
		return true, nil
	})
	if err != nil || !empty || observations != 2 {
		t.Fatalf("two empty observations = (%t, %v), calls=%d", empty, err, observations)
	}

	observations = 0
	empty, err = RequireConsecutiveEmpty(t.Context(), func(context.Context) (bool, error) {
		observations++
		return observations == 1, nil
	})
	if err != nil || empty || observations != 2 {
		t.Fatalf("nonconsecutive empty observations = (%t, %v), calls=%d", empty, err, observations)
	}
}
