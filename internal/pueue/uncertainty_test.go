package pueue_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/fixturepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/supervisorwait"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestBootstrapCleanupCommandFaultPreservesLifecycleUncertainty(t *testing.T) {
	for _, settled := range []bool{true, false} {
		t.Run(map[bool]string{true: "settled", false: "late"}[settled], func(t *testing.T) {
			root, pending, owner := newBootstrapPolicyFixture(t)
			commandErr := errors.New("status command exited after its observation window")
			if settled {
				transport.CompletePending(pending, transport.CommandResult{Err: commandErr})
			}
			resultErr := pueue.WithBootstrapLockContext(t.Context(), root, func(context.Context) error {
				return &transport.InFlightError{Pending: pending}
			})
			found := errors.As(resultErr, owner)
			if !supervisorwait.UncertainOnly(resultErr) {
				t.Fatalf("command outcome changed actual lifecycle uncertainty: %v", resultErr)
			}
			if !found || *owner == nil {
				t.Fatal("completed command diagnostics have no cleanup owner")
			}
			transport.CompletePending(pending, transport.CommandResult{Err: commandErr})
			awaitBootstrapPolicyOwner(t, *owner)
			if !supervisorwait.UncertainOnly(resultErr) || errors.Is(resultErr, commandErr) {
				t.Fatalf("late outcome changed the same lifecycle error graph: %v", resultErr)
			}
			if !errors.Is((*owner).Err(), commandErr) || (*owner).CleanupPending() {
				t.Fatalf("command diagnostics/custody lost: %v", (*owner).Err())
			}
		})
	}
}

func newBootstrapPolicyFixture(t *testing.T) (string, *transport.Pending, **pueue.BootstrapCleanupError) {
	t.Helper()
	dir, permitRemoval := fixturepath.Retained(t, "delegate-bootstrap-policy-")
	root := dir.Path()
	pending := transport.NewPending(nil, nil)
	var owner *pueue.BootstrapCleanupError
	t.Cleanup(func() {
		transport.CompletePending(pending, transport.CommandResult{})
		if owner != nil {
			awaitBootstrapPolicyOwner(t, owner)
			closeErr := owner.Close()
			if owner.CleanupPending() {
				t.Errorf("bootstrap policy fixture retained at %s: %v", root, closeErr)
				return
			}
			// Command diagnostics are asserted by the test. A release fault still
			// prevents claiming native closure or removing the owned path.
			if !errors.Is(errors.Unwrap(owner), protocol.ErrInFlight) {
				t.Errorf("bootstrap policy release fault at %s: %v", root, closeErr)
				return
			}
		}
		permitRemoval()
	})
	return root, pending, &owner
}

func awaitBootstrapPolicyOwner(t *testing.T, owner *pueue.BootstrapCleanupError) {
	t.Helper()
	select {
	case <-owner.Done():
	case <-time.After(hanglimit.Duration):
		t.Fatal("bootstrap policy cleanup did not complete naturally")
	}
}
