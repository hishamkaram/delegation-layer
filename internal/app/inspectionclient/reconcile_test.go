package inspectionclient_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	"github.com/hishamkaram/delegation-layer/internal/app/inspectionclient"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
)

func TestReconcileInspectionWorkerDoesNotRecoverItsOwnPrivateSupervisor(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	bound, logPath, _ := runtimefixture.NewUncertainGroupSupervisorWithConfig(t, store.RootID, supervisorroot.ConfigPath(store.Root))
	operation := pollfixture.NewInspectionPollTestOperation(t, store, bound)
	if err := operation.RecordReceiptContext(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	statusPath := filepath.Join(filepath.Dir(logPath), "status.json")
	pollfixture.WriteInspectionPollTestStatus(t, statusPath, operation, false)
	if err := os.WriteFile(filepath.Join(store.Root, ".supervisor", "bootstrap.lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithDeadline(t.Context(), operation.Deadline())
	defer cancel()
	supervisor, identity, err := inspectionclient.Reconcile(ctx, operation, operation.Request().Binding.Supervisor, pueue.Options{
		Environment:        append(os.Environ(), "FAKE_LOG="+logPath, "FAKE_STATUS="+statusPath),
		ObservationTimeout: time.Second,
	})
	if err != nil || supervisor == nil {
		t.Fatalf("worker could not observe its running private row: supervisor=%v err=%v", supervisor, err)
	}
	if closeErr := supervisor.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if identity.NumericTaskID == nil || *identity.NumericTaskID != 7 {
		t.Fatalf("worker did not retain its saved private row: %+v", identity)
	}

	data, readErr := os.ReadFile(logPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	log := string(data)
	if calls := strings.Count(log, "---\n"); calls != 1 || strings.Count(log, "arg=status\n") != 1 {
		t.Fatalf("worker did not make one bounded status observation: calls=%d log=%s", calls, log)
	}
	if strings.Contains(log, "arg=--version\n") || strings.Contains(log, "arg=shutdown\n") {
		t.Fatalf("worker attempted private-supervisor recovery: %s", log)
	}
}
