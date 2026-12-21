package migrationqueue_test

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/migrationqueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	lifecyclefixturebudgetfixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/budgetfixture"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// refuseMigrationQueueProof fails every directory barrier of its store.
type refuseMigrationQueueProof struct {
	faultfixture.BaseFaultInjector
	hits int
}

func (f *refuseMigrationQueueProof) OnDirBarrier(string) error {
	f.hits++
	return errors.New("injected migration queue proof failure")
}

// The migration policy proves the ended task records it decides on. A failed
// proof is a storage fault a retry repeats: it is neither a reason to migrate
// the supervisor nor active work.
func TestPrivateMigrationQueueProofFailureIsNotMigrationState(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	td, _ := lifecyclefixture.NewAppTaskInStoreWithSupervisorConfig(t, store, "cccccccccccccccccccccccccccccccc", false, nil, supervisorroot.ConfigPath(store.Root))
	meta := lifecyclefixturebudgetfixture.PrepareAppBudgetRecords(t, td)
	label := "delegate:" + store.RootID + ":" + td.TaskID
	jobs := []queuestatus.Job{{ID: 7, Label: &label, State: queueprotocol.StateEnded, Group: "default"}}
	fault := &refuseMigrationQueueProof{}
	store.SetFaultInjector(fault)
	err := pueue.WithBootstrapLockContext(t.Context(), store.Root, func(locked context.Context) error {
		return migrationqueue.Assess(locked, store, meta.SupervisorConfig, jobs)
	})
	store.SetFaultInjector(nil)
	if fault.hits == 0 || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) || errors.Is(err, grouprecord.ErrGroupMigrationRequired) || errors.Is(err, grouprecord.ErrGroupMigrationBusy) {
		t.Fatalf("migration policy over a failed proof = %v after %d barriers; want uncertain durability and no migration sentinel", err, fault.hits)
	}
}
