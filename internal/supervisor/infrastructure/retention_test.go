package infrastructure

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraobservation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/observation"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// Component wrapper represents a failed host cleanup while retaining actual
// production resources. No finalizer or forced GC establishes lease ownership.
type retainedPreparationTestError struct {
	store   *taskdir.Store
	lease   *taskdir.LifetimeOwnerLease
	control *taskdir.ControlDir
	cause   error
}

func (*retainedPreparationTestError) RetainsResidentCleanup() {}
func (*retainedPreparationTestError) Error() string           { return "retained preparation cleanup" }
func (e *retainedPreparationTestError) Unwrap() error         { return e.cause }

func TestOwnerServerRetainsLaterCleanupOwnerAfterOrdinaryDiagnostic(t *testing.T) {
	var retained *retainedPreparationTestError
	f := newOwnerServerFixture(t, &ownerServerTestHost{ensure: func(context.Context, Operation, infralaunch.LaunchContext, infraobservation.DaemonStartGuard, DaemonWaitOwner) (infradisposition.Disposition, error) {
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, errors.Join(errors.New("operation fault"), retained)
	}})
	retained = newRetainedPreparationTestError(t, f.root)
	f.expectedCleanupFault = retained
	first := errors.New("earlier ordinary diagnostic")
	f.server.connectionFault(first)
	f.start()
	connection := f.dial(t)
	if err := ownerframe.WriteOwnerFrame(connection, f.request(t, ownerframe.OwnerEnsureOwn)); err != nil {
		t.Fatal(err)
	}
	if reply := readServerReply(t, connection); reply.Code != ownerframe.OwnerFault {
		t.Fatalf("resource failure reply: %s", reply.Code)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	if err := f.server.stopAcceptAndDrain(ctx); !prooferr.AnyErrorNode(err, func(node error) bool {
		var owner *retainedPreparationTestError
		return errors.As(node, &owner) && owner == retained
	}) {
		t.Fatalf("drain lost actual later cleanup owner: %v", err)
	}
	if !errors.Is(f.server.diagnostic(), first) {
		t.Fatal("ordinary bounded diagnostic changed")
	}
	if !f.server.isClosing() {
		t.Fatal("retained cleanup did not close admission")
	}
	retained.assertLeaseHeld(t, ctx)
}

func newRetainedPreparationTestError(t *testing.T, root string) *retainedPreparationTestError {
	t.Helper()
	store, err := taskdir.OpenStoreWithPredicatesContext(t.Context(), root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	owner := &retainedPreparationTestError{store: store, cause: errors.New("injected host cleanup result")}
	t.Cleanup(func() {
		if owner.lease != nil {
			if releaseErr := owner.lease.Release(); releaseErr != nil {
				t.Error(releaseErr)
				return
			}
		}
		if owner.control != nil {
			if closeErr := owner.control.Close(); closeErr != nil {
				t.Error(closeErr)
				return
			}
		}
		if closeErr := owner.store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	owner.control, err = store.OpenInfrastructureContext(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	owner.lease, err = owner.control.AcquireLifetimeOwner(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return owner
}

// The generic control lifetime owner is an actual native resource. This checks
// retained custody without reinstating the rejected all-writer root fence.
func (e *retainedPreparationTestError) assertLeaseHeld(t *testing.T, ctx context.Context) {
	t.Helper()
	peer, err := e.store.OpenInfrastructureContext(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := peer.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	candidate, acquireErr := peer.TryAcquireLifetimeOwnerContext(ctx)
	if candidate != nil {
		if releaseErr := candidate.Release(); releaseErr != nil {
			t.Fatal(releaseErr)
		}
	}
	if !errors.Is(acquireErr, task.ErrLockBusy) {
		t.Fatalf("retained native lifetime custody disappeared: %v", acquireErr)
	}
}

// A host preparation that retains resident cleanup ends the owner work with
// an identity refusal. When the host failure carries a failed durability
// proof, that proof keeps its own class and no identity verdict is attached.
func TestOwnerServerRetainedCleanupKeepsUncertainDurabilityUnclassified(t *testing.T) {
	for name, uncertain := range map[string]bool{"uncertain durability": true, "ordinary fault": false} {
		t.Run(name, func(t *testing.T) {
			var retained *retainedPreparationTestError
			cause := infrapreparation.PreparationCauseEvidenceFault
			if uncertain {
				cause = infrapreparation.PreparationCauseUncertainDurability
			}
			f := newOwnerServerFixture(t, &ownerServerTestHost{
				ensure: func(context.Context, Operation, infralaunch.LaunchContext, infraobservation.DaemonStartGuard, DaemonWaitOwner) (infradisposition.Disposition, error) {
					if uncertain {
						return infradisposition.Disposition{}, errors.Join(prooferr.ErrUncertainDurability, retained)
					}
					return infradisposition.Disposition{}, errors.Join(task.ErrEvidenceFault, retained)
				},
				// The host classifies the failure by its own class; the retained
				// cleanup is not an independent fault beside it.
				classify: func(error) infrapreparation.PreparationFailure {
					return infrapreparation.PreparationFailure{Causes: cause}
				},
			})
			retained = newRetainedPreparationTestError(t, f.root)
			f.expectedCleanupFault = retained
			work := acceptedOwnerWork{request: f.request(t, ownerframe.OwnerEnsureOwn), operation: f.entry.operation, selected: f.birthContext(t), selectedReference: f.entry.operation.defaultContextReference()}
			_, err := f.server.executePreparation(t.Context(), work)
			if !errors.As(err, &retained) || errors.Is(err, prooferr.ErrUncertainDurability) != uncertain || errors.Is(err, infraorigin.ErrIdentity) == uncertain {
				t.Fatalf("retained cleanup preparation = %v; want uncertain=%t and identity only without it", err, uncertain)
			}
		})
	}
}
