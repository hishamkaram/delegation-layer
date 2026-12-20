package originadmission_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/connectorfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
)

func TestConnectorReopenRejectsStaleMembership(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	root := connectorfixture.Enable(t, store)
	_, err := store.OriginBarrierContext(t.Context(), "gateway", "recovery", "", "generation", root)
	testassert.Must(t, err)
	inventory, err := store.OriginInventoryContext(t.Context(), "gateway", "generation", "", 10, root)
	testassert.Must(t, err)
	origin := &taskorigin.GatewayOrigin{GatewayID: "gateway", AdmissionGeneration: "generation", OperationID: "operation", PrincipalRef: "principal", GatewayRequestSHA256: strings.Repeat("b", 64)}
	_, err = store.FenceTaskNamespaceContext(t.Context(), strings.Repeat("e", 32), origin)
	testassert.Must(t, err)
	_, err = store.OriginReopenContext(t.Context(), "gateway", "recovery", "generation", inventory.CompletenessReceipt, root)
	if !errors.Is(err, task.ErrRequestConflict) {
		t.Fatalf("stale inventory reopened admission: %v", err)
	}
	refreshed, err := store.OriginInventoryContext(t.Context(), "gateway", "generation", "", 10, root)
	testassert.Must(t, err)
	if len(refreshed.Entries) != 1 || refreshed.Entries[0].Resolution != "permanently_refused" || refreshed.Entries[0].Receipt != nil {
		t.Fatalf("refusal absent from canonical inventory: %+v", refreshed)
	}
	_, err = store.OriginReopenContext(t.Context(), "gateway", "recovery", "generation", refreshed.CompletenessReceipt, root)
	testassert.Must(t, err)
}

func TestConnectorOriginBarrierAllowsUnrelatedLifetimeOwner(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	root := connectorfixture.Enable(t, store)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	control, err := taskdir.OpenStore(store.Root)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, control.Close()) })
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, owner.Release()) })
	state, err := control.OriginBarrierContext(t.Context(), "gateway", "recovery", "", "generation", root)
	testassert.Must(t, err)
	if state == nil || state.AdmissionOpen || state.Generation != "generation" {
		t.Fatalf("unrelated lifetime owner blocked barrier: %+v", state)
	}
}

func TestConnectorOriginReopenAllowsUnrelatedLifetimeOwner(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	root := connectorfixture.Enable(t, store)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	control, err := taskdir.OpenStore(store.Root)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, control.Close()) })
	_, err = control.OriginBarrierContext(t.Context(), "gateway", "recovery", "", "generation", root)
	testassert.Must(t, err)
	inventory, err := control.OriginInventoryContext(t.Context(), "gateway", "generation", "", 10, root)
	testassert.Must(t, err)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, owner.Release()) })
	state, err := control.OriginReopenContext(t.Context(), "gateway", "recovery", "generation", inventory.CompletenessReceipt, root)
	testassert.Must(t, err)
	if state == nil || !state.AdmissionOpen || state.Generation != "generation" {
		t.Fatalf("unrelated lifetime owner blocked reopen: %+v", state)
	}
}
