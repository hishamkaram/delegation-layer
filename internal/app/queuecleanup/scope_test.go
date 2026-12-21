package queuecleanup_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	custodyfixture "github.com/hishamkaram/delegation-layer/internal/app/custody/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/app/queuecleanup"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/custodycase"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// TestPrivateFullCustodyScopeReleasesTaskCustodyWithoutQueueRows: a full
// capture reconciles every task directory independently of queue rows. Closed
// custody is released, an open lifetime, an unplaced task and a partially
// created directory release nothing, and one task's missing pool is reported
// without skipping the others. A row-scoped capture touches no ordinary task.
func TestPrivateFullCustodyScopeReleasesTaskCustodyWithoutQueueRows(t *testing.T) {
	store, unplaced, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, unplaced)
	config := supervisorroot.ConfigPath(store.Root)
	_, rejected := custodyfixture.NewPlaced(t, store, strings.Repeat("d", 32), config, lifetimerecord.LifetimeTerminationCompleted)
	_, missing := custodyfixture.NewPlaced(t, store, strings.Repeat("e", 32), config, lifetimerecord.LifetimeTerminationBudget)
	_, open := custodyfixture.NewPlaced(t, store, strings.Repeat("f", 32), config, custodyfixture.LifetimeOpen)
	if err := os.Mkdir(filepath.Join(store.Root, "tasks", strings.Repeat("1", 32)), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := queuecleanup.ReleaseCustody(t.Context(), store.Root, supervisorref.SupervisorRef{}, pueue.PrivateTerminalCustodyScope{}); err != nil {
		t.Fatal(err)
	}
	if !custodyfixture.Pending(t, rejected) {
		t.Fatal("a row-scoped capture released ordinary task custody")
	}
	restore := custodyfixture.MovePool(t, missing.CustodyPlacement)
	err := queuecleanup.ReleaseCustody(t.Context(), store.Root, supervisorref.SupervisorRef{}, pueue.PrivateTerminalCustodyScope{Full: true})
	restore()
	if err == nil || !strings.Contains(err.Error(), missing.TaskID) {
		t.Fatalf("full custody fault = %v, want the missing pool's task reported", err)
	}
	if custodyfixture.Pending(t, rejected) {
		t.Fatal("one task's pool fault skipped an independent closed task")
	}
	if !custodyfixture.Pending(t, missing) || !custodyfixture.Pending(t, open) {
		t.Fatal("a missing pool or an open lifetime was released")
	}
	custodycase.RunOwner(t, store.Root)
	if custodyfixture.Pending(t, missing) || !custodyfixture.Pending(t, open) {
		t.Fatal("the next full pass did not release only the restored closed pool")
	}
}
