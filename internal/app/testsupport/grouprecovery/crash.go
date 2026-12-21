package grouprecovery

import (
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalstate"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryalias"
	supervisorgroup "github.com/hishamkaram/delegation-layer/internal/supervisor/group"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Crash is the publication window between publishing a successor and
// removing its predecessor alias. The caller retains custody of both clients.
type Crash struct {
	Transition                historicalstate.Transition
	Legacy, Successor         grouprecord.GroupRequestRecord
	Config, Changed           []byte
	Path, LegacyDir, Commands string
}

func (crashCase Crash) Inject(t *testing.T, store *taskdir.Store, owner *componentfixture.Owner, previous, current *pueue.Client) {
	t.Helper()
	crash := errors.New("simulated process exit before group completion")
	beforeWaits := len(owner.DaemonWaits())
	err := pueue.WithBootstrapLock(t.Context(), store.Root, func() error {
		if prepareErr := inspectiongroup.PrepareGroupMigration(t.Context(), store, crashCase.Legacy, crashCase.Successor); prepareErr != nil {
			return prepareErr
		}
		published, found, readErr := bindingrecord.Read(store.Root)
		if readErr != nil || !found || published != crashCase.Transition.Predecessor {
			return prooferr.Classify(queueprotocol.ErrBinding, readErr)
		}
		if migrateErr := current.MigratePrivateSupervisorWithLock(t.Context(), store.Root); migrateErr != nil {
			return migrateErr
		}
		// Recreate the exact crash window after successor publication and
		// migration-journal cleanup but before recovery-alias retirement.
		if writeErr := os.WriteFile(crashCase.Path, crashCase.Config, 0o600); writeErr != nil {
			return writeErr
		}
		recoveryErr := previous.PersistPrivateRecoveryBinding(store.Root)
		restoreErr := os.WriteFile(crashCase.Path, crashCase.Changed, 0o600)
		if recoveryErr != nil {
			return recoveryErr
		}
		if restoreErr != nil {
			return restoreErr
		}
		return crash
	})
	owner.OwnDaemonClients(current, beforeWaits)
	if !errors.Is(err, crash) {
		t.Fatalf("crash injection did not reach the successor-published boundary: %v", err)
	}
	if complete, completeErr := inspectiongroup.GroupMigrationComplete(t.Context(), store, crashCase.Legacy, crashCase.Successor); completeErr != nil || complete {
		t.Fatalf("injected crash unexpectedly completed group migration: complete=%t err=%v", complete, completeErr)
	}
}

func (crashCase Crash) RequirePending(t *testing.T, store *taskdir.Store) {
	t.Helper()
	var published, complete bool
	err := pueue.WithBootstrapLock(t.Context(), store.Root, func() error {
		var checkErr error
		published, checkErr = generationhistory.EdgePublishedWithLock(t.Context(), store.Root, crashCase.Transition.Predecessor, crashCase.Transition.Successor)
		if checkErr != nil {
			return checkErr
		}
		complete, checkErr = generationhistory.EdgeCompleteWithLock(t.Context(), store.Root, crashCase.Transition.Predecessor, crashCase.Transition.Successor)
		return checkErr
	})
	if err != nil || !published || complete {
		t.Fatalf("crash fixture does not preserve published A-to-B edge with pending cleanup: published=%t complete=%t err=%v", published, complete, err)
	}
	persistedLegacy, err := inspectiongroup.ReadGroupRequest(t.Context(), store)
	if err != nil || !reflect.DeepEqual(persistedLegacy, crashCase.Legacy) {
		t.Fatalf("private migration changed the immutable group source: persisted=%+v expected=%+v err=%v", persistedLegacy, crashCase.Legacy, err)
	}
}

func (crashCase Crash) Replay(t *testing.T, store *taskdir.Store, current *pueue.Client) {
	t.Helper()
	if err := os.RemoveAll(crashCase.LegacyDir); err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, crashCase.Commands, nil)

	err := pueue.WithBootstrapLock(t.Context(), store.Root, func() error {
		return supervisorgroup.MigrateInspectionGroup(t.Context(), store, current, pueue.DefaultObservationTimeout, crashCase.Legacy)
	})
	if err != nil {
		t.Fatalf("retry did not complete the exact published migration: %v", err)
	}
	crashCase.requireComplete(t, store)
	if err := pueue.WithBootstrapLock(t.Context(), store.Root, func() error {
		return supervisorgroup.MigrateInspectionGroup(t.Context(), store, current, pueue.DefaultObservationTimeout, crashCase.Legacy)
	}); err != nil {
		t.Fatalf("replaying group completion was not idempotent: %v", err)
	}
}

func (crashCase Crash) requireComplete(t *testing.T, store *taskdir.Store) {
	t.Helper()
	if complete, completeErr := inspectiongroup.GroupMigrationComplete(t.Context(), store, crashCase.Legacy, crashCase.Successor); completeErr != nil || !complete {
		t.Fatalf("retry did not publish group completion: complete=%t err=%v", complete, completeErr)
	}
	head, migrated, err := inspectiongroup.ReadGroupHead(t.Context(), store)
	if err != nil || !migrated || !reflect.DeepEqual(head, crashCase.Successor) {
		t.Fatalf("group head did not advance to exact successor: head=%+v migrated=%t err=%v", head, migrated, err)
	}
	if present, presentErr := recoveryalias.Present(store.Root); presentErr != nil || present {
		t.Fatalf("retry did not retire the predecessor recovery alias: present=%t err=%v", present, presentErr)
	}
	if complete, completeErr := generationhistory.Complete(store.Root, crashCase.Transition.Successor); completeErr != nil || !complete {
		t.Fatalf("retry did not finish private successor cleanup: complete=%t err=%v", complete, completeErr)
	}
}
