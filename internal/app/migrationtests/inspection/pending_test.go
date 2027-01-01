package inspection

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	supervisorgroup "github.com/hishamkaram/delegation-layer/internal/supervisor/group"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/testutil/commandhold"
	"github.com/hishamkaram/delegation-layer/internal/testutil/deadlinefixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestEnsureInspectionGroupRetainsUncertainCreate(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	bound, logPath, donePath := runtimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	release := commandhold.Hold(t, logPath)
	defer release()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{}, 1)
	client := runtimefixture.NewObservedInspectionTestClient(t, bound, logPath, 10*time.Second, func(event queueprotocol.CommandEvent) {
		if event.Stage == "started" && strings.Contains("\x00"+strings.Join(event.Argv, "\x00")+"\x00", "\x00group\x00") {
			select {
			case started <- struct{}{}:
			default:
			}
			cancel()
		}
	}, "FAKE_AFTER="+filepath.Join(filepath.Dir(logPath), "status-after.json"), "FAKE_DONE="+donePath)

	err := supervisorgroup.EnsureInspectionGroupWithMigrationContext(ctx, store, client, inspectioncontract.AdmissionTimeout, false)
	pending := runtimefixture.AssertRetainedInspectionPending(t, err)
	settled := false
	t.Cleanup(func() {
		if !settled {
			runtimefixture.DrainInspectionPending(t, pending)
		}
	})
	select {
	case <-started:
	default:
		t.Fatal("group command did not start before the caller stopped observing")
	}
	release()
	runtimefixture.DrainInspectionPending(t, pending)
	settled = true
	logData, readErr := os.ReadFile(logPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if _, statErr := os.Stat(donePath); statErr != nil {
		t.Fatalf("uncertain create did not settle naturally: %v; log=%s", statErr, logData)
	}
	if count := strings.Count(string(logData), "arg=group\n"); count != 1 {
		t.Fatalf("group creation was launched %d times: err=%v log=%s", count, err, logData)
	}
	if count := strings.Count(string(logData), "arg=status\n"); count != 1 {
		t.Fatalf("unfinished creation caused %d status commands", count)
	}
	if err = supervisorgroup.EnsureInspectionGroup(store, client, inspectioncontract.AdmissionTimeout); err != nil {
		t.Fatalf("settled uncertain creation was not observed by the next caller: %v", err)
	}
	logData, readErr = os.ReadFile(logPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if count := strings.Count(string(logData), "arg=group\n"); count != 1 {
		t.Fatalf("settled creation was retried %d times: %s", count, logData)
	}
	if count := strings.Count(string(logData), "arg=status\n"); count != 2 {
		t.Fatalf("next caller did not take one fresh snapshot: %d: %s", count, logData)
	}
}

func TestStopLegacyInspectionSupervisorPreservesDispatchedOwnership(t *testing.T) {
	bound, logPath, donePath := runtimefixture.NewUncertainGroupSupervisor(t, "shutdown-ownership")
	ctx, cancel := deadlinefixture.NewControllableDeadlineContext(t.Context(), hanglimit.Duration)
	defer cancel()
	client := runtimefixture.NewObservedInspectionTestClient(t, bound, logPath, hanglimit.Duration, func(event queueprotocol.CommandEvent) {
		if event.Stage == "started" && slices.Contains(event.Argv, "shutdown") {
			ctx.Expire()
		}
	}, "FAKE_DONE="+donePath)

	dispatched, err := client.ShutdownDispatched(ctx)
	if !dispatched {
		t.Fatalf("shutdown ownership was lost after dispatch: err=%v", err)
	}
	if err == nil {
		t.Fatal("timed-out shutdown was reported as successful")
	}
	runtimefixture.WaitForTestPath(t, filepath.Join(filepath.Dir(logPath), "shutdown-done"))
	invocations, readErr := os.ReadFile(logPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if count := strings.Count(string(invocations), "arg=shutdown\n"); count != 1 {
		t.Fatalf("shutdown command was dispatched %d times after ownership transferred: %s", count, invocations)
	}
}
