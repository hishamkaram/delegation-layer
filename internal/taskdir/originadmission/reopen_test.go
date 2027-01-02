package originadmission_test

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/connectorfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/originadmission"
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

// A barrier may not bring back a generation or a recovery that its journal
// already holds, however old: a late request of that time would match it again.
func TestConnectorBarrierRefusesIdentifiersFromItsJournal(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	root := connectorfixture.Enable(t, store)
	barrier := func(recovery, expected, generation string) (*originadmission.Record, error) {
		return store.OriginBarrierContext(t.Context(), "gateway", recovery, expected, generation, root)
	}
	_, err := barrier("recovery-1", "", "generation-1")
	testassert.Must(t, err)
	second, err := barrier("recovery-2", "generation-1", "generation-2")
	testassert.Must(t, err)
	before := journalRecords(t, store)
	for name, reused := range map[string][2]string{
		"generation": {"recovery-3", "generation-1"},
		"recovery":   {"recovery-1", "generation-3"},
	} {
		if record, reuseErr := barrier(reused[0], "generation-2", reused[1]); record != nil || !errors.Is(reuseErr, task.ErrRequestConflict) {
			t.Errorf("reused %s: %+v, %v", name, record, reuseErr)
		}
	}
	replay, err := barrier("recovery-2", "generation-1", "generation-2")
	if err != nil || *replay != *second {
		t.Errorf("replay = %+v, %v, want %+v", replay, err, second)
	}
	if after := journalRecords(t, store); !slices.Equal(after, before) {
		t.Errorf("journal = %v, want %v", after, before)
	}
	third, err := barrier("recovery-3", "generation-2", "generation-3")
	if err != nil || third.Generation != "generation-3" || third.Sequence != second.Sequence+1 {
		t.Fatalf("fresh identifiers: %+v, %v", third, err)
	}
}

func journalRecords(t *testing.T, store *taskdir.Store) []string {
	t.Helper()
	records, err := filepath.Glob(filepath.Join(store.Root, "gateway-origins", "*", "*.json"))
	testassert.Must(t, err)
	if len(records) == 0 {
		t.Fatal("the journal is empty")
	}
	return records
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
