package launchorigin

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"

	originfixture "github.com/hishamkaram/delegation-layer/internal/app/launchorigin/testsupport"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
)

func TestOperationalEnvironmentRebasesOnlyOrigin(t *testing.T) {
	a, b := originfixture.Store(t), originfixture.Store(t)
	incoming, err := infraorigin.NewOrigin(a.Root, a.RootID)
	if err != nil {
		t.Fatal(err)
	}
	// Lifetime owns this private marker. Its literal here is only a preservation
	// assertion; app production code never reads or classifies it.
	selected := []string{"CUSTOM=unchanged", "RAW=\xff", "PWD=first", "PWD=second", "DELEGATION_LAYER_PROCESS_SCOPE=finite-owner"}
	polluted, err := infraorigin.WithOrigin(selected, incoming)
	if err != nil {
		t.Fatal(err)
	}
	polluted = append(polluted, infraorigin.OriginEnvironment+"=malformed old locator")
	original := slices.Clone(polluted)
	result, err := Bind(t.Context(), b, polluted)
	if err != nil {
		t.Fatal(err)
	}
	originfixture.AssertOrigin(t, result, b)
	if !slices.Equal(originfixture.WithoutOrigin(result), selected) || !slices.Equal(polluted, original) {
		t.Fatal("overlay changed non-origin bytes or caller snapshot")
	}
	result[0] = "changed owned result"
	if !slices.Equal(polluted, original) {
		t.Fatal("overlay result aliased caller snapshot")
	}
	for _, environment := range [][]string{nil, {}} {
		got, prepareErr := Bind(t.Context(), b, environment)
		if prepareErr != nil || len(got) != 1 {
			t.Fatal("empty selected scope inherited ambient entries")
		}
		originfixture.AssertOrigin(t, got, b)
	}
}

func TestOperationalEnvironmentRefusesInvalidStoreContext(t *testing.T) {
	store := originfixture.Store(t)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Bind(canceled, store, []string{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation cause lost: %v", err)
	}
	if _, err := Bind(t.Context(), nil, []string{}); !errors.Is(err, os.ErrInvalid) {
		t.Fatalf("nil store: %v", err)
	}
	rootID := store.RootID
	store.RootID = "malformed"
	if _, err := Bind(t.Context(), store, []string{}); err == nil {
		t.Fatal("malformed root identity accepted")
	}
	store.RootID = rootID
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Bind(t.Context(), store, []string{}); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed store: %v", err)
	}
}
