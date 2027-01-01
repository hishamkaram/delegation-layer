package observation

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionqueue"
	admissionruntimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	admissionstagefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/stagefixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/testutil/commandhold"
)

func TestAwaitInspectionRetainsInFlightSupervisorObservation(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	request := supervisorfixtureinspection.NewInspectionRequest(t, store)
	request.TaskID = strings.Repeat("b", 32)
	bound, logPath := supervisorfixtureinspection.NewBlockingSupervisor(t, store.RootID)
	release := commandhold.Hold(t, logPath)
	defer release()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client := admissionruntimefixture.NewObservedInspectionTestClient(t, bound, logPath, 10*time.Second, func(event queueprotocol.CommandEvent) {
		if event.Stage == "started" && strings.Contains("\x00"+strings.Join(event.Argv, "\x00")+"\x00", "\x00status\x00") {
			cancel()
		}
	})
	digest := strings.Repeat("a", 64)
	operation, err := inspectionop.OpenOperation(store, request, inspectioncontract.Binding{
		DefinitionRevision: "inspection-v1", DefinitionSHA256: digest,
		HelperExecutable: "/usr/bin/true", HelperSHA256: digest,
		WorkerExecutable: "/usr/bin/true", WorkerSHA256: digest,
		Supervisor: client.Binding(),
	}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	facts, err := Await(ctx, operation, client, inspectionqueue.Submission{}, admissionstagefixture.DiscardStageCleanup)
	pending := admissionruntimefixture.AssertRetainedInspectionPending(t, err)
	if facts != nil || !errors.Is(err, queueprotocol.ErrInFlight) {
		t.Fatalf("in-flight observation result facts=%s err=%v", facts, err)
	}
	release()
	admissionruntimefixture.DrainInspectionPending(t, pending)
	invocations, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if count := strings.Count(string(invocations), "arg=status\n"); count != 1 {
		t.Fatalf("status command was launched %d times while first remained in flight: %s", count, invocations)
	}
}
