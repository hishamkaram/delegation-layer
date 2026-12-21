package workspacecommandworker

import (
	"errors"
	"strings"
	"testing"
	"time"

	launchfixture "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"

	"github.com/hishamkaram/delegation-layer/internal/task"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
)

func workspaceWorkerIdentityOperation(t *testing.T, legacy bool, path string, deadline time.Time) *workspaceoperation.Operation {
	t.Helper()
	store := inspectionfixture.NewInspectionStore(t)
	request := workspace.OperationRequest{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, OperationID: strings.Repeat("a", 32), WorkspaceID: strings.Repeat("b", 32),
		Kind: workspace.OperationCapture, Subject: usecontract.Subject{Kind: usecontract.SubjectTask, ID: strings.Repeat("c", 32), SHA256: strings.Repeat("d", 64)},
		Deadline: deadline.UTC().Format(time.RFC3339Nano), WorkerExecutable: path,
		ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1,
		Supervisor:         generation.ContinuationSupervisorRef(store.Root, strings.Repeat("e", 64), "unix:/fixture/pueue.sock"),
	}
	if legacy {
		request.ExecutableIdentity = ""
		// Canonical historical data, unrelated to the loaded test executable.
		request.WorkerSHA256 = strings.Repeat("f", 64)
	}
	operation, err := workspaceoperation.OpenOperation(t.Context(), store, request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return operation
}

func TestWorkspaceLoadedWorkerUsesRecordedPathDeadlineAndReceiptWithoutHash(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(map[bool]string{false: "installed", true: "historical"}[legacy], func(t *testing.T) {
			operation := workspaceWorkerIdentityOperation(t, legacy, launchfixture.Executable(t), time.Now().Add(time.Minute))
			digest := operation.Digest()
			if err := validate(t.Context(), operation); !task.RecordAbsent(err) {
				t.Fatalf("worker without accepted receipt ran: %v", err)
			}
			if err := operation.RecordReceipt(t.Context(), 9); err != nil {
				t.Fatal(err)
			}
			if err := validate(t.Context(), operation); err != nil {
				t.Fatalf("loaded selected worker required executable bytes: %v", err)
			}
			if operation.Digest() != digest {
				t.Fatal("worker validation rewrote accepted operation")
			}
		})
	}
}

func TestWorkspaceLoadedWorkerRefusesDifferentPathAndExpiredDeadline(t *testing.T) {
	for _, expired := range []bool{false, true} {
		t.Run(map[bool]string{false: "different path", true: "expired"}[expired], func(t *testing.T) {
			path, deadline := "/another/delegate-run", time.Now().Add(time.Minute)
			if expired {
				path, deadline = launchfixture.Executable(t), time.Now().Add(-time.Second)
			}
			operation := workspaceWorkerIdentityOperation(t, false, path, deadline)
			if err := validate(t.Context(), operation); !errors.Is(err, taskfault.ErrIdentityMismatch) {
				t.Fatalf("unqualified loaded worker accepted: %v", err)
			}
		})
	}
}
