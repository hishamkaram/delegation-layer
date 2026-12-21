package taskdir

import (
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
)

func TestReadOnlyNeverStartedRequiresSettledCanonicalProof(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td, expected := readOnlyRefusedTask(t, store)
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	before := testfiles.Snapshot(t, store.Root)
	proven, reference, err := reader.ReadNeverStartedTaskContext(t.Context(), td.TaskID)
	if err != nil || proven || reference != "" {
		t.Fatalf("unsettled refusal became complete: %t %q %v", proven, reference, err)
	}
	if after := testfiles.Snapshot(t, store.Root); !reflect.DeepEqual(before, after) {
		t.Fatalf("passive proof created owner or other records: before %v after %v", before, after)
	}
	settled, _, err := td.ProveUnlaunchedTaskReferenceContext(t.Context())
	testassert.Must(t, err)
	if !settled {
		t.Fatal("fixture settlement failed")
	}
	before = testfiles.Snapshot(t, store.Root)
	proven, reference, err = reader.ReadNeverStartedTaskContext(t.Context(), td.TaskID)
	if err != nil || !proven || reference != expected {
		t.Fatalf("settled proof lost: %t %q %v", proven, reference, err)
	}
	if after := testfiles.Snapshot(t, store.Root); !reflect.DeepEqual(before, after) {
		t.Fatalf("passive proof changed settled storage: before %v after %v", before, after)
	}
	requireMaintenanceReleased(t, store)
}

func TestReadOnlyNeverStartedRetainsBusyOwnerAsUnproven(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td, _ := readOnlyRefusedTask(t, store)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, owner.Release()) })
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	proven, reference, err := reader.ReadNeverStartedTaskContext(t.Context(), td.TaskID)
	if err != nil || proven || reference != "" {
		t.Fatalf("busy owner became never-started proof: %t %q %v", proven, reference, err)
	}
}

func TestReadOnlyProofCleanupRetainsRootUntilExactLeaseRelease(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td, _ := readOnlyRefusedTask(t, store)
	settled, _, err := td.ProveUnlaunchedTaskReferenceContext(t.Context())
	testassert.Must(t, err)
	if !settled {
		t.Fatal("fixture settlement failed")
	}
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	testassert.Must(t, err)
	fault := &partialOwnerFault{owner: true, cause: errors.New("injected proof owner unlock")}
	reader.store.SetFaultInjector(fault)
	_, _, err = reader.ReadNeverStartedTaskContext(t.Context(), td.TaskID)
	var retained *LifetimeOwnerCleanupError
	if !errors.Is(err, fault.cause) || !errors.As(err, &retained) || retained.Lease() == nil {
		t.Fatalf("proof discarded exact cleanup ownership: %v", err)
	}
	t.Cleanup(func() {
		fault.owner = false
		testassert.Must(t, retained.Lease().Release())
		testassert.Must(t, reader.Close())
	})
	if closeErr := reader.Close(); !errors.Is(closeErr, fault.cause) {
		t.Fatalf("close hid unresolved cleanup: %v", closeErr)
	}
	if _, statErr := reader.store.rootHandle.Stat("."); statErr != nil {
		t.Fatalf("root closed while cleanup retained it: %v", statErr)
	}
	fault.owner = false
	testassert.Must(t, retained.Lease().Release())
	testassert.Must(t, reader.Close())
	if _, statErr := reader.store.rootHandle.Stat("."); !errors.Is(statErr, os.ErrClosed) {
		t.Fatalf("resolved reader did not close root: %v", statErr)
	}
}
