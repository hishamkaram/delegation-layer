package custody

import (
	"errors"
	"os"
	"strings"
	"testing"

	custodyfixture "github.com/hishamkaram/delegation-layer/internal/app/custody/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeplacement "github.com/hishamkaram/delegation-layer/internal/task/lifetime/placement"
)

func custodyTestRegistration(ownerKind string, placement *lifetimeplacement.LifetimeCustodyPlacement) *lifetimerecord.LifetimeRegistrationRecord {
	return &lifetimerecord.LifetimeRegistrationRecord{
		RootID: strings.Repeat("1", 32), TaskID: strings.Repeat("2", 32), OwnerKind: ownerKind,
		CustodyPlacement: placement.Clone(),
	}
}

func TestRecordedLifetimeCustodyAcceptsNewUnplacedOwners(t *testing.T) {
	placement := &lifetimeplacement.LifetimeCustodyPlacement{Version: lifetimeplacement.LifetimeCustodyPlacementVersion, PoolRoot: "/var/lib/delegate/pool", PoolID: strings.Repeat("a", 64)}
	for _, kind := range []string{lifetimerecord.LifetimeOwnerTask, lifetimerecord.LifetimeOwnerInspection} {
		if custody, err := bind(custodyTestRegistration(kind, nil)); err != nil || custody != nil {
			t.Fatalf("%s registration without placement: %v, %v; want no custody", kind, custody, err)
		}
		custody, err := bind(custodyTestRegistration(kind, placement))
		if err != nil || custody == nil {
			t.Fatalf("%s legacy registration: custody %v, error %v", kind, custody, err)
		}
		if got, want := custody.namespace.String(), strings.Repeat("1", 32)+"-"+kind+"-"+strings.Repeat("2", 32); got != want {
			t.Fatalf("%s namespace = %q, want %q", kind, got, want)
		}
		if got := custody.pool.Root(); got != placement.PoolRoot {
			t.Fatalf("%s pool root = %q, want recorded %q", kind, got, placement.PoolRoot)
		}
	}
	custody, err := bind(custodyTestRegistration(lifetimerecord.LifetimeOwnerWorkspace, nil))
	if err != nil || custody != nil {
		t.Fatalf("workspace registration: custody %v, error %v, want none", custody, err)
	}
	if _, err = bind(custodyTestRegistration(lifetimerecord.LifetimeOwnerWorkspace, placement)); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("workspace registration with placement: %v, want evidence fault", err)
	}
	if _, err = bind(custodyTestRegistration("other", placement)); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("unknown owner kind: %v, want evidence fault", err)
	}
}

func TestLegacyCustodyViewRemainsUntilOwnerRelease(t *testing.T) {
	placement := custodyfixture.NewPlacement(t)
	registration := custodyTestRegistration(lifetimerecord.LifetimeOwnerTask, placement)
	owner, err := bind(registration)
	if err != nil || owner == nil {
		t.Fatalf("recorded custody = %v, %v", owner, err)
	}
	if pending, err := owner.pool.ReleasePending(owner.namespace); err != nil || pending {
		t.Fatalf("fresh owner witness = %t, %v, want absent", pending, err)
	}
	custodyfixture.BindView(t, registration)
	if pending, err := owner.pool.ReleasePending(owner.namespace); err != nil || !pending {
		t.Fatalf("legacy retained view witness = %t, %v, want present", pending, err)
	}
}

func TestLegacyCustodyReleaseRefusesReplacedPool(t *testing.T) {
	placement := custodyfixture.NewPlacement(t)
	registration := custodyTestRegistration(lifetimerecord.LifetimeOwnerTask, placement)
	custody, err := bind(registration)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(placement.PoolRoot); err != nil {
		t.Fatal(err)
	}
	custodyfixture.WritePool(t, placement.PoolRoot, strings.Repeat("b", 64))
	if err := custody.pool.ReleaseOwner(t.Context(), custody.namespace); err == nil {
		t.Fatal("release accepted a pool whose identity was replaced")
	}
}

func TestLifetimeCustodyResolverRetainsForeignPool(t *testing.T) {
	placement := custodyfixture.NewPlacement(t)
	registration := custodyTestRegistration(lifetimerecord.LifetimeOwnerTask, placement)
	custodyfixture.BindView(t, registration)

	foreign := custodyfixture.NewPlacement(t)
	recorded := *registration
	recorded.CustodyPlacement = &lifetimeplacement.LifetimeCustodyPlacement{Version: placement.Version, PoolRoot: foreign.PoolRoot, PoolID: placement.PoolID}
	if custody, err := bind(&recorded); err != nil {
		t.Fatal(err)
	} else if err = custody.pool.ReleaseOwner(t.Context(), custody.namespace); err == nil {
		t.Fatal("a pool with a different identity accepted the release")
	}

	if !custodyfixture.Pending(t, registration) {
		t.Fatal("foreign pool lookup released the recorded views")
	}
}
