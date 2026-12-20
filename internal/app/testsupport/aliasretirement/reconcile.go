package aliasretirement

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/groupmigration"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalgroup"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalstate"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryalias"
	supervisorgroup "github.com/hishamkaram/delegation-layer/internal/supervisor/group"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Prepare(t *testing.T, store *taskdir.Store, transition historicalstate.Transition, previous *pueue.Client, statusPath string) {
	t.Helper()
	inspectionPredecessor := inspectionPredecessorBinding(store, transition)
	legacyGroup := historicalgroup.Request(store.RootID, inspectionPredecessor)
	historicalgroup.Open(t, store, inspectionPredecessor)
	successor := legacyGroup
	successor.Supervisor = transition.Successor
	groupmigration.Publish(t, store, legacyGroup, successor)
	if err := pueue.WithBootstrapLock(t.Context(), store.Root, func() error {
		return previous.PersistPrivateRecoveryBinding(store.Root)
	}); err != nil {
		t.Fatal(err)
	}
	status := []byte(`{"tasks":{},"groups":{"delegation-inspection-` + store.RootID + `":{"status":"Running","parallel_tasks":1}}}`)
	if err := os.WriteFile(statusPath, status, 0o600); err != nil {
		t.Fatal(err)
	}
}

func inspectionPredecessorBinding(store *taskdir.Store, transition historicalstate.Transition) supervisorref.SupervisorRef {
	inspectionPredecessor := transition.Predecessor
	inspectionPredecessor.Endpoint = "unix:" + filepath.Join(store.Root, ".supervisor", "run", "inspection-predecessor.sock")
	return inspectionPredecessor
}

func RequirePending(t *testing.T, store *taskdir.Store, transition historicalstate.Transition) {
	t.Helper()
	if complete, completeErr := generationhistory.Complete(store.Root, transition.Successor); completeErr != nil || complete {
		t.Fatalf("successor unexpectedly complete before predecessor alias retirement: complete=%t err=%v", complete, completeErr)
	}
	if recovered, found, readErr := recoveryalias.Read(store.Root); readErr != nil || !found || recovered != transition.Predecessor {
		t.Fatalf("recovery alias does not preserve predecessor A: found=%t binding=%+v err=%v", found, recovered, readErr)
	}
	if present, presentErr := recoveryalias.Present(store.Root); presentErr != nil || !present {
		t.Fatalf("completed migration recovery alias was not created: present=%v err=%v", present, presentErr)
	}
}

func Reconcile(t *testing.T, store *taskdir.Store, current *pueue.Client) {
	t.Helper()
	// This is successful reconciliation, not a deadline fault. Use the same
	// bounded admission allowance as the production inspection path.
	if err := supervisorgroup.EnsureInspectionGroupWithMigration(store, current, inspectioncontract.AdmissionTimeout, true); err != nil {
		t.Fatalf("normal inspection bootstrap did not reconcile the completed migration: %v", err)
	}
}

func RequireRetired(t *testing.T, store *taskdir.Store, transition historicalstate.Transition) {
	t.Helper()
	if present, presentErr := recoveryalias.Present(store.Root); presentErr != nil || present {
		t.Fatalf("completed migration recovery alias remained: present=%v err=%v", present, presentErr)
	}
	if complete, completeErr := generationhistory.Complete(store.Root, transition.Successor); completeErr != nil || !complete {
		t.Fatalf("successor did not become complete after predecessor alias retirement: complete=%t err=%v", complete, completeErr)
	}
}
