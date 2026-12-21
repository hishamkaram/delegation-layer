package app

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/unexpectedexpiry"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacepublication"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/stimulus"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"
	checkoutfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/mapping"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceworker "github.com/hishamkaram/delegation-layer/internal/workspaces/worker"
)

const verificationSignalMode = "--workspace-verification-signal"

// runVerificationProbe executes only in the verification child. A normal exit
// fails the parent assertion, including when either artifact could not be sent.
func runVerificationProbe(args []string) bool {
	if len(args) != 1 || args[0] != verificationSignalMode {
		return false
	}
	if _, err := os.Stdout.WriteString("signal-stdout"); err != nil {
		log.Print(err)
		return true
	}
	if _, err := os.Stderr.WriteString("signal-stderr"); err != nil {
		log.Print(err)
		return true
	}
	if err := stimulus.StopSelf(); err != nil {
		log.Print(err)
	}
	return true
}

func TestSignaledWorkspaceVerificationRetainsDurableDiagnostics(t *testing.T) {
	store, operation := newWorkspaceSignalTestOperation(t)
	request, deadline := operation.Request(), operation.Deadline()
	var candidate workspace.OperationResult
	workErr, stopErr := execution.RunSupervised(deadline, execution.SupervisedOptions{Stopper: unexpectedexpiry.Stopper{}}, func(scope execution.PreflightScope) error {
		var actionErr error
		candidate, actionErr = workspaceworker.RunAction(scope, store, operation, os.Environ())
		return actionErr
	})
	if workErr != nil || stopErr != nil {
		t.Fatalf("signal result escaped its action interpretation: %v %v", workErr, stopErr)
	}
	if candidate.Status != "failed" || candidate.ReasonCode != "verification_command_signaled" || candidate.CommandExit != nil || len(candidate.Artifacts) != 2 {
		t.Fatalf("signal discarded the observed command result: %+v", candidate)
	}
	if err := workspacepublication.Result(t.Context(), store, operation, candidate); err != nil {
		t.Fatalf("signal diagnostics could not be committed: %v", err)
	}
	stored, err := operation.Result(t.Context())
	if err != nil || stored.ReasonCode != "verification_command_signaled" || len(stored.Artifacts) != 2 {
		t.Fatalf("stored signal verdict=%+v error=%v", stored, err)
	}
	for _, artifact := range stored.Artifacts {
		if err = workspaceresult.ValidateArtifact(t.Context(), store, request.OperationID, artifact); err != nil {
			t.Fatal(err)
		}
		content, readErr := os.ReadFile(filepath.Join(workspaceoperation.ScratchPath(store.Root, request.OperationID), artifact.Name))
		if readErr != nil || string(content) != "signal-"+artifact.Name {
			t.Fatalf("signal lost %s content: %q %v", artifact.Name, content, readErr)
		}
	}
}

func newWorkspaceSignalTestOperation(t *testing.T) (*taskdir.Store, *workspaceoperation.Operation) {
	t.Helper()
	resource, _ := checkoutfixture.New(t)
	store, err := openStore(resource.StateRoot(), Dependencies{ResourceChecker: resourcecheck.Clear()}.storeDependencies(), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	digest := taskdigest.ComputeSHA256([]byte("signal verification"))
	deadline := time.Now().Add(time.Minute)
	request := workspace.OperationRequest{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, WorkspaceID: resource.Request().WorkspaceID,
		OperationID: strings.Repeat("f", 32), Kind: workspace.OperationVerify,
		Subject:  usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: strings.Repeat("e", 32), SHA256: digest},
		Deadline: deadline.UTC().Format(time.RFC3339Nano), WorkerExecutable: "/fixture/delegate-run", WorkerSHA256: digest,
		Supervisor: admissioncleanupfixture.ContinuationSupervisorRef(store.Root, digest, "unix:/fixture/pueue.sock"),
		Arguments:  []string{executable, verificationSignalMode},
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
	return store, operation
}
