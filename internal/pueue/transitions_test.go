package pueue

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func TestBindingPublicationIncompleteFailureIsNotPremutationRefusal(t *testing.T) {
	fixture := newBusyPreparedPrivateObservation(t)
	path := identityrecord.BindingPath(fixture.stateRoot)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	err := WithBootstrapLockContext(t.Context(), fixture.stateRoot, func(ctx context.Context) error {
		return fixture.legacy.EnsurePrivateSupervisorBindingWithLock(ctx, fixture.stateRoot)
	})
	published, found, readErr := bindingrecord.Read(fixture.stateRoot)
	if readErr != nil || !found || published != fixture.legacy.Binding() {
		t.Fatalf("fixture did not reach actual binding publication: found=%t err=%v published=%+v", found, readErr, published)
	}
	assertPrivateTransitionPostconditionError(t, err)
}

func assertPrivateTransitionPostconditionError(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) || errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("post-publication failure changed its original contract: %v", err)
	}
	want := protocol.ErrPrivateSupervisorMigrationRequired.Error() + ": published private supervisor transition is incomplete"
	if err.Error() != want {
		t.Fatalf("post-publication failure changed its error context: got=%q want=%q", err, want)
	}
	if errors.Is(err, ErrPrivateSupervisorTransitionIncomplete) {
		t.Errorf("post-publication failure advertised a pre-mutation refusal: %v", err)
	}
}

func TestPrivateCompletionCannotSucceedWithoutRefusalCause(t *testing.T) {
	fixture := newBusyPreparedPrivateObservation(t)
	if err := ensurePrivateSupervisorMigrationComplete(fixture.stateRoot, fixture.legacy.Binding(), nil); err == nil {
		t.Fatal("a missing refusal cause turned an incomplete lifecycle into success")
	}
}
