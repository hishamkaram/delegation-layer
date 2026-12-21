package submission

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorfixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisorfixturegeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/operationtest"
)

type installedOperationRuntime struct {
	operationtest.UnavailableRuntime
	runner string
}

func (r installedOperationRuntime) ManagedRunner() (string, error) { return r.runner, nil }

func TestWorkspaceOperationWriterRecordsInstalledPathWithoutProgramDigest(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	runner := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run")
	supervisorfixtureexecutable.WriteExecutable(t, runner, "installed workspace worker")
	binding := supervisorfixturegeneration.ContinuationSupervisorRef(store.Root, strings.Repeat("a", 64), "unix:/fixture/pueue.sock")
	data, err := controlrecord.MarshalCanonical(struct {
		SchemaVersion int                         `json:"schema_version"`
		Binding       supervisorref.SupervisorRef `json:"binding"`
	}{task.SchemaVersion, binding})
	if err != nil {
		t.Fatal(err)
	}
	// Canonical historical data only. No daemon or generation authority exists.
	err = pueue.WithBootstrapLockContext(t.Context(), store.Root, func(context.Context) error {
		return os.WriteFile(filepath.Join(store.Root, ".supervisor", "supervisor.identity.json"), data, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano)
	subject := usecontract.Subject{Kind: usecontract.SubjectTask, ID: strings.Repeat("b", 32), SHA256: strings.Repeat("c", 64)}
	request, actualRuntime, err := newWorkspaceOperationRequest(t.Context(), store, OperationOptions{Runtime: installedOperationRuntime{runner: runner}}, strings.Repeat("d", 32), OperationSpec{Kind: workspace.OperationCapture, Subject: subject, Budget: time.Minute, Deadline: deadline})
	if err != nil {
		t.Fatal(err)
	}
	if actualRuntime != (supervisorref.SupervisorRef{}) {
		t.Fatal("expired metadata fabricated a runtime")
	}
	if request.ExecutableIdentity != execidentity.ExecutableIdentityInstalledPathV1 || request.WorkerSHA256 != "" || request.WorkerExecutable != runner || request.Supervisor != binding || request.Subject != subject || request.Deadline != deadline {
		t.Fatalf("operation writer lost selected worker or canonical input: %+v", request)
	}
}

func TestWorkspaceOperationSelectedWorkerDoesNotRetargetAcceptedPath(t *testing.T) {
	root := supervisorfixturepaths.CanonicalTempDir(t)
	runner := filepath.Join(root, "installed-worker")
	supervisorfixtureexecutable.WriteExecutable(t, runner, "workspace worker")
	if err := validateWorkspaceOperationExecutable(root, runner); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "other-worker")
	if err := os.Symlink(runner, alias); err != nil {
		t.Fatal(err)
	}
	if err := validateWorkspaceOperationExecutable(root, alias); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("accepted path was silently retargeted: %v", err)
	}
	legacy := filepath.Join(root, ".supervisor", "delegate-run-"+strings.Repeat("a", 64))
	if err := validateWorkspaceOperationExecutable(root, legacy); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("historical copied executable became a new command: %v", err)
	}
	if err := os.Remove(runner); err != nil {
		t.Fatal(err)
	}
	if err := validateWorkspaceOperationExecutable(root, runner); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing accepted installation did not retain its cause: %v", err)
	}
}
