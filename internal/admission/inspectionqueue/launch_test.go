package inspectionqueue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	admissionruntimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	admissionstagefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/stagefixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/testutil/commandhold"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestSubmitInspectionOnceRetainsInFlightSupervisorCommand(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	request := supervisorfixtureinspection.NewInspectionRequest(t, store)
	request.TaskID = strings.Repeat("c", 32)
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
	runner, err := filepath.EvalSymlinks("/usr/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	workerSHA := strings.Repeat("b", 64)
	digest := strings.Repeat("a", 64)
	operation, err := inspectionop.OpenOperation(store, request, inspectioncontract.Binding{
		DefinitionRevision: "inspection-v1", DefinitionSHA256: digest,
		HelperExecutable: "/usr/bin/true", HelperSHA256: digest,
		WorkerExecutable: runner, WorkerSHA256: workerSHA,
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
	_, err = SubmitOnce(ctx, operation, client, runner, store.Root, admissionstagefixture.DiscardStageCleanup)
	pending := admissionruntimefixture.AssertRetainedInspectionPending(t, err)
	if !errors.Is(err, queueprotocol.ErrInFlight) {
		t.Fatalf("in-flight submission returned %v", err)
	}
	release()
	admissionruntimefixture.DrainInspectionPending(t, pending)
	invocations, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if count := strings.Count(string(invocations), "arg=status\n"); count != 1 {
		t.Fatalf("status command was launched %d times while submission remained in flight: %s", count, invocations)
	}
}

func TestInspectionLaunchAlwaysUsesGuardian(t *testing.T) {
	launch := guardedInspectionLaunch("/tmp/custom-delegate-run", "/tmp/delegate-state")
	if launch.RunnerExecutable != "/tmp/custom-delegate-run" || launch.RootPath != "/tmp/delegate-state" || !launch.Supervised {
		t.Fatalf("inspection launch is not guardian supervised: %+v", launch)
	}
}

func TestSubmitInspectionOnceRejectsWorkerChangedAfterClaim(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	request := supervisorfixtureinspection.NewInspectionRequest(t, store)
	request.TaskID = strings.Repeat("d", 32)
	client, logPath := supervisorfixtureinspection.NewBlockingSupervisor(t, store.RootID)
	runner, err := filepath.EvalSymlinks("/usr/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("b", 64)
	definitionDigest := strings.Repeat("a", 64)
	operation, err := inspectionop.OpenOperation(store, request, inspectioncontract.Binding{
		DefinitionRevision: "inspection-v1", DefinitionSHA256: definitionDigest,
		HelperExecutable: "/usr/bin/true", HelperSHA256: definitionDigest,
		WorkerExecutable: runner, WorkerSHA256: digest,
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
	changedRunner := filepath.Join(t.TempDir(), "changed-worker")
	if err = os.WriteFile(changedRunner, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	changedRunner, err = filepath.EvalSymlinks(changedRunner)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
	defer cancel()
	_, err = SubmitOnce(ctx, operation, client, changedRunner, store.Root, admissionstagefixture.DiscardStageCleanup)
	if !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("changed worker reached supervisor boundary: %v", err)
	}
	invocations, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if count := strings.Count(string(invocations), "arg=status\n"); count != 0 {
		t.Fatalf("changed worker launched supervisor observation %d times: %s", count, invocations)
	}
}
