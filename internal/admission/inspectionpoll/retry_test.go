package inspectionpoll

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
)

func TestInspectionPollingStopsWhenSupervisorCommandIsInFlight(t *testing.T) {
	pending := &pueue.Pending{}
	if !shouldStop(&pueue.InFlightError{Pending: pending}) {
		t.Fatal("in-flight supervisor command remained pollable")
	}
	if shouldStop(&pueue.InFlightError{}) {
		t.Fatal("in-flight error without a retained command stopped polling")
	}
	if shouldStop(queueprotocol.ErrUnknown) {
		t.Fatal("ordinary observation uncertainty stopped polling")
	}
}

func TestInspectionStatusSchemaFailureIsTerminal(t *testing.T) {
	retry, err := Classify(
		queueobservation.InspectionObservation{}, errors.Join(queueprotocol.ErrUnknown, commandstatus.ErrStatusOperational, &json.SyntaxError{}),
	)
	if retry || err == nil || RetryCause(err) != nil {
		t.Fatalf("schema failure classified as retry=%t err=%v", retry, err)
	}
}

func TestInspectionStatusClassificationNeverRetriesAuthorityFaults(t *testing.T) {
	for _, fault := range []error{
		taskfault.ErrIdentityMismatch,
		task.ErrEvidenceFault,
		queueprotocol.ErrBinding,
		queueprotocol.ErrConfiguration,
	} {
		retry, err := Classify(
			queueobservation.InspectionObservation{}, errors.Join(commandstatus.ErrStatusOperational, fault),
		)
		if retry || !errors.Is(err, fault) {
			t.Fatalf("authority fault %v classified as retry=%t err=%v", fault, retry, err)
		}
	}
}

// Match the completed control command contract without starting a process.
type completedStatusExitError struct{}

func (completedStatusExitError) Error() string { return "status failed" }
func (completedStatusExitError) Exited() bool  { return true }
func (completedStatusExitError) ExitCode() int { return 23 }

func TestInspectionStatusRetryRequiresCleanFailure(t *testing.T) {
	_, empty := queuestatus.ParseQueueSnapshotStream(strings.NewReader(""), testsupport.FixtureVersion)
	causeassert.Require(t, "empty status", empty, queueprotocol.ErrUnknown, io.EOF)
	for _, tc := range []struct {
		name  string
		cause error
	}{
		{"exit", completedStatusExitError{}},
		{"exit without output", errors.Join(completedStatusExitError{}, empty)},
		{"temporarily unavailable", &os.PathError{Op: "fork/exec", Path: "pueue", Err: syscall.EAGAIN}},
		{"descriptor limit", syscall.EMFILE},
		{"system descriptor limit", syscall.ENFILE},
		{"out of memory", syscall.ENOMEM},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The queue reader adds ErrUnknown after classifying the command.
			status := errors.Join(queueprotocol.ErrUnknown, commandstatus.ObservationError(tc.cause))
			retry, result := Classify(queueobservation.InspectionObservation{}, status)
			if !retry {
				t.Fatalf("clean transient status stopped polling: %v", result)
			}
			causeassert.Require(t, "retry cause", RetryCause(result), tc.cause, commandstatus.ErrStatusTransient, commandstatus.ErrStatusOperational, queueprotocol.ErrUnknown)

			closeErr := &os.PathError{Op: "close", Path: "queue-writer-intent.lock", Err: syscall.EIO}
			requireStatusFault(t, "lease release", errors.Join(status, closeErr), tc.cause, closeErr)
			captureErr := &os.PathError{Op: "read", Path: "status", Err: syscall.EIO}
			captured := commandstatus.ObservationError(errors.Join(tc.cause, captureErr))
			requireStatusFault(t, "status capture", errors.Join(queueprotocol.ErrUnknown, captured), tc.cause, captureErr)
		})
	}
}

func requireStatusFault(t *testing.T, stage string, observed, cause, fault error) {
	t.Helper()
	retry, result := Classify(queueobservation.InspectionObservation{}, observed)
	if retry || RetryCause(result) != nil {
		t.Errorf("%s fault was classified as retryable: %v", stage, result)
	}
	causeassert.Require(t, stage, result, cause, fault, syscall.EIO, queueprotocol.ErrUnknown, commandstatus.ErrStatusOperational)
}
