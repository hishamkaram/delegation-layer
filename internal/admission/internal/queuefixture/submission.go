package queuefixture

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	admissionterminal "github.com/hishamkaram/delegation-layer/internal/admission/terminal"
	admissionsupervisorfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/supervisorfixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// concurrentSubmissionFixture is a ready private generation with one
// concurrent inspection journal awaiting its create-once submission.
type Submission struct {
	Store       *taskdir.Store
	Supervisor  *pueue.Client
	StatusCalls *atomic.Int32
	Operation   *inspectionop.Operation
	Runner      string
}

func NewSubmission(t *testing.T) Submission {
	t.Helper()
	return NewObservedSubmission(t, nil)
}

func NewObservedSubmission(t *testing.T, observer func(queueprotocol.CommandEvent)) Submission {
	t.Helper()
	store := supervisorfixtureinspection.NewInspectionStore(t)
	supervisor, statusCalls, _ := admissionsupervisorfixture.NewTerminalEventInspectionSupervisorWithObserver(t, store, admissionterminal.TerminalEvidence{}, nil, observer)
	runner, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	runner, err = filepath.EvalSymlinks(runner)
	if err != nil {
		t.Fatal(err)
	}
	runnerSHA := strings.Repeat("a", 64)
	request := supervisorfixtureinspection.NewInspectionRequest(t, store)
	operation, err := inspectionop.OpenConcurrentOperation(store, request, inspectioncontract.Binding{
		DefinitionRevision: providercontract.RuntimeInspectionRevision,
		DefinitionSHA256:   taskdigest.ComputeSHA256([]byte("runtime-definition")),
		CapabilitySHA256:   taskdigest.ComputeSHA256([]byte("runtime-capability")),
		HelperExecutable:   runner,
		HelperSHA256:       runnerSHA,
		WorkerExecutable:   runner,
		WorkerSHA256:       runnerSHA,
		Supervisor:         supervisor.Binding(),
	}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return Submission{Store: store, Supervisor: supervisor, StatusCalls: statusCalls, Operation: operation, Runner: runner}
}

func (f Submission) ClaimClient(t *testing.T, lease *admissionsupervisorfixture.SubmissionLease) *pueue.Client {
	t.Helper()
	saved := f.Supervisor.Binding()
	// The owner path selects external command preparation. A lost claim
	// prevents Start, so the fixture executable must never run as the owner.
	supervisor, err := pueue.NewClient(saved, pueue.Options{
		ControlOwnerExecutable: saved.ClientExecutable, Environment: os.Environ(),
		Observer: lease.Observe, ObservationTimeout: inspectioncontract.AdmissionTimeout,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := supervisor.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return supervisor
}
