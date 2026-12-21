package scopepoll

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestWaitForEmptyUsesInjectedPolling(t *testing.T) {
	observations := []bool{false, false, true}
	sleeps := 0
	err := UntilEmpty(context.Background(), time.Millisecond, func() (bool, error) {
		value := observations[0]
		observations = observations[1:]
		return value, nil
	}, func(context.Context, time.Duration) error {
		sleeps++
		return nil
	})
	if err != nil {
		t.Fatalf("UntilEmpty returned error: %v", err)
	}
	if sleeps != 2 {
		t.Fatalf("sleep calls = %d, want 2", sleeps)
	}
}

func TestWaitForEmptyReturnsObservationError(t *testing.T) {
	wantErr := errors.New("observation failed")
	err := UntilEmpty(context.Background(), time.Millisecond, func() (bool, error) {
		return false, wantErr
	}, func(context.Context, time.Duration) error {
		t.Fatal("sleep should not run after an observation error")
		return nil
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("UntilEmpty error = %v, want %v", err, wantErr)
	}
}
