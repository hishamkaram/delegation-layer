// Package custody releases legacy lifetime views. The registration is the
// sole authority for a placement. Only durable closure authorizes release
// or removal of its owner. A passive read only reports remaining work.
// New lifetimes do not create pools or bind executables into them.
package custody

import (
	"context"
	"fmt"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	guardianrecovery "github.com/hishamkaram/delegation-layer/internal/guardian/recovery"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeplacement "github.com/hishamkaram/delegation-layer/internal/task/lifetime/placement"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec/legacypool"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// binding is one registration's recorded pool and owner namespace.
type binding struct {
	pool      *legacypool.Pool
	namespace legacypool.Namespace
}

// ValidateRegistration checks a lifetime child's recorded coordinates before
// it opens its scope. This neither creates nor releases any pool views.
func ValidateRegistration(registration *lifetimerecord.LifetimeRegistrationRecord) error {
	_, err := bind(registration)
	return err
}

// bind resolves the exact recorded pool and the owner's
// namespace. The family readers already bind RootID, TaskID and OwnerKind to
// this record owner. A nil result is a registration without a placement, which
// is the normal form for new lifetimes and for registrations predating custody.
func bind(registration *lifetimerecord.LifetimeRegistrationRecord) (*binding, error) {
	if registration == nil {
		return nil, task.ErrEvidenceFault
	}
	switch registration.OwnerKind {
	case lifetimerecord.LifetimeOwnerWorkspace:
		if registration.CustodyPlacement != nil {
			return nil, fmt.Errorf("%w: workspace lifetime registration has a custody placement", task.ErrEvidenceFault)
		}
		return nil, nil
	case lifetimerecord.LifetimeOwnerTask, lifetimerecord.LifetimeOwnerInspection:
	default:
		return nil, fmt.Errorf("%w: unknown lifetime owner kind %q", task.ErrEvidenceFault, registration.OwnerKind)
	}
	placement := registration.CustodyPlacement
	if placement == nil {
		return nil, nil
	}
	if err := lifetimeplacement.ValidateLifetimeCustodyPlacement(placement); err != nil {
		return nil, prooferr.Classify(task.ErrEvidenceFault, err)
	}
	pool, err := legacypool.NewPoolWithIdentity(placement.PoolRoot, placement.PoolID)
	if err != nil {
		return nil, err
	}
	namespace, err := legacypool.NewNamespace(registration.RootID + "-" + registration.OwnerKind + "-" + registration.TaskID)
	if err != nil {
		return nil, err
	}
	return &binding{pool: pool, namespace: namespace}, nil
}

// registered returns the custody a lifetime registration
// recorded, or nil for no registration or a registration without placement.
func registered(ctx context.Context, records guardianclosure.ClosureRecords) (*binding, error) {
	registration, err := guardianrecovery.OptionalRegistration(records.ReadLifetimeRegistrationContext(ctx))
	if err != nil || registration == nil {
		return nil, err
	}
	return bind(registration)
}

// ObserveReleasePending reports remaining work only for visibly closed
// lifetimes. This passive observation cannot authorize release or removal.
func ObserveReleasePending(ctx context.Context, records guardianclosure.ClosureRecords) (bool, error) {
	custody, err := registered(ctx, records)
	if err != nil || custody == nil {
		return false, err
	}
	if _, err = guardianclosure.ReadClosureProof(ctx, records); err != nil {
		if guardianclosure.ProofPendingOnly(err) {
			return false, nil
		}
		return false, err
	}
	return custody.pool.ReleasePending(custody.namespace)
}

// Release releases the recorded owner's views after canonical
// closure. Pending closure and unplaced registrations change nothing. A
// missing, replaced or aliased pool returns the pool's concrete cause and stays
// unresolved for the next attempt.
func Release(ctx context.Context, records guardianclosure.DurableClosureRecords, report func(error)) error {
	custody, err := registered(ctx, records)
	if err != nil || custody == nil {
		return err
	}
	// An owner already released needs no proof, and observation stays passive.
	pending, err := custody.pool.ReleasePending(custody.namespace)
	if err != nil || !pending {
		return err
	}
	// The release outlives the closure that authorizes it, so it proceeds
	// only on a closure whose records were proven durable.
	if _, err = guardianclosure.ReadDurableClosureProof(ctx, records); err != nil {
		if guardianclosure.ProofPendingOnly(err) {
			return nil
		}
		return err
	}
	return custody.pool.WithFailureReporter(report).ReleaseOwner(ctx, custody.namespace)
}

// PendingForRemoval reports whether the recorded owner may still hold
// views. Its false answer authorizes removing the owner, so closure must be
// proven durable first: pending closure is pending, and a failed proof is an
// error, never a release. It changes no record and no pool.
func PendingForRemoval(ctx context.Context, records guardianclosure.DurableClosureRecords) (bool, error) {
	custody, err := registered(ctx, records)
	if err != nil || custody == nil {
		return false, err
	}
	if _, err = guardianclosure.ReadDurableClosureProof(ctx, records); err != nil {
		if guardianclosure.ProofPendingOnly(err) {
			return true, nil
		}
		return false, err
	}
	return custody.pool.ReleasePending(custody.namespace)
}
