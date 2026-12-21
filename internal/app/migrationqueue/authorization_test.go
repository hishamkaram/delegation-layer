package migrationqueue_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/migrationqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/migrationlease"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

func TestAuthorizePrivateMigrationQueueOwnsTerminalEvidence(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	root := store.Root
	rootID := store.RootID
	taskID := strings.Repeat("b", 32)
	td, _ := lifecyclefixture.NewAppTaskInStoreWithSupervisorConfig(t, store, taskID, false, nil, supervisorroot.ConfigPath(root))
	_, meta, err := td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	migrationlease.Initialize(t, root)
	if err = errors.Join(td.Close(), store.Close()); err != nil {
		t.Fatal(err)
	}
	label := "delegate:" + rootID + ":" + taskID
	if err := migrationqueue.Authorize(t.Context(), root, meta.SupervisorConfig, []queuestatus.Job{{ID: 7, Label: &label, State: queueprotocol.StateEnded}}); !errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("ended task without terminal evidence was authorized: %v", err)
	}
	if err := migrationqueue.Authorize(t.Context(), root, meta.SupervisorConfig, []queuestatus.Job{{ID: 7, Label: &label, State: queueprotocol.StateRunning}}); !errors.Is(err, pueue.ErrPrivateSupervisorMigrationBusy) {
		t.Fatalf("active migration work was not blocked: %v", err)
	}
}
