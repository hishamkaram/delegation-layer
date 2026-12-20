package pueue

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/commandline"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/commandlog"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/workerlaunch"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
)

func TestStagedWorkspaceSubmissionUsesWorkspaceGuardianAndExactPermit(t *testing.T) {
	fake, store := newPrivateInspectionSupervisor(t, "ok")
	id := strings.Repeat("b", 32)
	digest := taskdigest.ComputeSHA256([]byte("workspace staged submission"))
	operation, err := workspaceoperation.OpenOperation(t.Context(), store, workspace.OperationRequest{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID,
		WorkspaceID: strings.Repeat("c", 32), OperationID: id,
		Kind: workspace.OperationProvision, Subject: usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: strings.Repeat("d", 32), SHA256: digest},
		Deadline:         time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano),
		WorkerExecutable: fake.executable, WorkerSHA256: digest, Supervisor: fake.client.Binding(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	identity := protocol.InspectionIdentity{RootID: store.RootID, TaskID: id, QueueGroup: "default"}
	launch := protocol.Launch{RunnerExecutable: fake.executable, RootPath: store.Root, Supervised: true, WorkspaceOperation: true}
	writeStagedInspectionStatusWithLaunch(t, fake, identity, 9, protocol.StateStashed, launch)
	permit, err := operation.SubmissionPermit(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_, err = fake.client.SubmitConcurrentInspectionStagedWithClaim(t.Context(), claimOf(permit), identity, launch, noApplicationGate(), func(observation queueobservation.InspectionObservation) error {
		return operation.RecordReceipt(t.Context(), observation.Job.ID)
	})
	if err != nil {
		t.Fatal(err)
	}
	assertWorkspaceStagedCommand(t, fake, launch, identity)
	receipt, err := operation.Receipt(t.Context())
	if err != nil || receipt.NumericTaskID != 9 {
		t.Fatalf("exact receipt was not committed before enqueue: %+v, %v", receipt, err)
	}
}

func assertWorkspaceStagedCommand(t *testing.T, fake *fakeSupervisor, launch protocol.Launch, identity protocol.InspectionIdentity) {
	t.Helper()
	adds := stagedInvocations(t, fake, "add")
	if len(adds) != 1 || len(stagedInvocations(t, fake, "enqueue")) != 1 {
		t.Fatalf("wrong add/enqueue cardinality: %+v", commandlog.Read(t, fake.logPath))
	}
	separator := slices.Index(adds[0], "--")
	expected := []string{launch.RunnerExecutable, "--workspace-operation", "--guardian", "--supervised", "--root", launch.RootPath, identity.TaskID}
	if separator < 0 || !slices.Equal(adds[0][separator+1:], expected) {
		t.Fatalf("workspace runner mode lost in staged add: %+v", adds[0])
	}
	if got := commandline.Command(workerlaunch.Inspection(launch, identity)...); got != commandline.Command(expected...) {
		t.Fatalf("staged reconciliation expects a different command: %q", got)
	}
}
