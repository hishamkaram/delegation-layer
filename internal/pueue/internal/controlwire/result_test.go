package controlwire

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os/exec"
	"strings"
	"syscall"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/commandclass"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
)

// signaledTestExitError has the process-fact shape of a command terminated by a
// signal without sending one.
type signaledTestExitError struct{}

func (signaledTestExitError) Error() string { return "signal: terminated" }
func (signaledTestExitError) ExitCode() int { return -1 }
func (signaledTestExitError) Exited() bool  { return false }

func naturalTestExit(t *testing.T) error {
	t.Helper()
	err := exec.Command(testsupport.FiniteExecutable(t, "exit 3")).Run()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 3 {
		t.Fatalf("fixture did not exit naturally with code 3: %v", err)
	}
	return err
}

type completionTestCase struct {
	name  string
	err   error
	want  commandclass.Kind
	errno syscall.Errno
	kind  string
}

func completionTestCases(t *testing.T) []completionTestCase {
	t.Helper()
	exitErr := naturalTestExit(t)
	readerErr := errors.New("status reader failed")
	pathErrno := &fs.PathError{Op: "open", Path: "/missing", Err: syscall.ENOENT}
	return []completionTestCase{
		{name: "pure exit", err: exitErr, want: commandclass.Exit, kind: "exit"},
		{name: "bounded empty status", err: errors.Join(exitErr, errors.Join(protocol.ErrUnknown, io.EOF)), want: commandclass.Exit, kind: "exit"},
		{name: "exit with control limit", err: errors.Join(exitErr, protocol.ErrControlLimit), want: commandclass.Exit, kind: "exit"},
		{name: "mixed reader", err: errors.Join(exitErr, readerErr), want: commandclass.Operational, kind: "wait"},
		{name: "malformed status", err: errors.Join(exitErr, protocol.ErrUnknown, fmt.Errorf("%w: invalid scalar", protocol.ErrUnknown)), want: commandclass.Operational, kind: "wait"},
		{name: "unknown without EOF", err: errors.Join(exitErr, fmt.Errorf("%w: missing status field", protocol.ErrUnknown)), want: commandclass.Operational, kind: "wait"},
		{name: "mixed errno", err: errors.Join(exitErr, pathErrno), want: commandclass.Operational, kind: "wait"},
		{name: "pure errno", err: pathErrno, want: commandclass.Errno, errno: syscall.ENOENT, kind: "errno"},
		{name: "errno with reader fault", err: errors.Join(pathErrno, readerErr), want: commandclass.Operational, kind: "wait"},
		{name: "signaled", err: signaledTestExitError{}, want: commandclass.Operational, kind: "wait"},
		{name: "two exits", err: errors.Join(exitErr, exitErr), want: commandclass.Operational, kind: "wait"},
		{name: "parsed empty status", err: errors.Join(exitErr, parsedStatusError(t, "")), want: commandclass.Exit, kind: "exit"},
		{name: "nested parsed empty status", err: errors.Join(errors.Join(exitErr), fmt.Errorf("status: %w", parsedStatusError(t, ""))), want: commandclass.Exit, kind: "exit"},
		{name: "parsed whitespace status", err: errors.Join(exitErr, parsedStatusError(t, " ")), want: commandclass.Operational, kind: "wait"},
		{name: "parsed truncated status", err: errors.Join(exitErr, parsedStatusError(t, `{"tasks"`)), want: commandclass.Operational, kind: "wait"},
		{name: "wrapped parsed nested truncation", err: fmt.Errorf("status: %w", errors.Join(exitErr, parsedStatusError(t, `{"tasks":{"0":`))), want: commandclass.Operational, kind: "wait"},
	}
}

// parsedStatusError is the actual parser error for a status stream.
func parsedStatusError(t *testing.T, data string) error {
	t.Helper()
	_, err := queuestatus.ParseQueueSnapshotStream(strings.NewReader(data), testsupport.FixtureVersion)
	if err == nil {
		t.Fatalf("status %q parsed successfully", data)
	}
	return err
}

func TestCommandCompletionClassifiesWholeError(t *testing.T) {
	for _, testCase := range completionTestCases(t) {
		if got := commandclass.Classify(testCase.err); got.Kind != testCase.want || got.Errno != testCase.errno {
			t.Errorf("%s: classification = %+v, want kind %d errno %d", testCase.name, got, testCase.want, testCase.errno)
		}
	}
	if got := commandclass.Classify(nil); got.Kind != commandclass.Operational {
		t.Errorf("nil error classified as %+v", got)
	}
}

// TestControlOwnerRecordRoundTripKeepsCompletionClass serializes each result
// through the owner's canonical wire record and checks that the reader sees
// the same completion class, so a mixed fault never arrives as a clean exit or
// errno.
func TestControlOwnerRecordRoundTripKeepsCompletionClass(t *testing.T) {
	for _, testCase := range completionTestCases(t) {
		t.Run(testCase.name, func(t *testing.T) {
			sent := transport.CommandResult{Started: true, PID: 42, ExitCode: 3, Err: testCase.err}
			if testCase.want == commandclass.Errno {
				sent = transport.CommandResult{ExitCode: -1, Err: testCase.err}
			}
			if kind := EncodeResult(sent).ErrorKind; kind != testCase.kind {
				t.Fatalf("wire kind = %q, want %q", kind, testCase.kind)
			}
			assertReceivedCompletion(t, testCase, roundTripControlOwnerRecord(t, sent).Err)
		})
	}
}

func assertReceivedCompletion(t *testing.T, testCase completionTestCase, received error) {
	t.Helper()
	if got := commandclass.Classify(received); got.Kind != testCase.want || got.Errno != testCase.errno {
		t.Fatalf("reader classification = %+v, want kind %d errno %d: %v", got, testCase.want, testCase.errno, received)
	}
	if errors.Is(received, protocol.ErrControlLimit) != errors.Is(testCase.err, protocol.ErrControlLimit) {
		t.Fatalf("control limit changed across the wire: %v", received)
	}
	if testCase.errno != 0 && !errors.Is(received, testCase.errno) {
		t.Fatalf("pure errno lost its identity: %v", received)
	}
	if !strings.Contains(received.Error(), testCase.err.Error()) {
		t.Fatalf("diagnostic text was lost: got %q want %q", received.Error(), testCase.err.Error())
	}
}

func roundTripControlOwnerRecord(t *testing.T, sent transport.CommandResult) transport.CommandResult {
	t.Helper()
	data, err := controlrecord.MarshalCanonical(EncodeResult(sent))
	if err != nil {
		t.Fatal(err)
	}
	var record Result
	if err = controlrecord.DecodeStrict(data, &record); err != nil {
		t.Fatal(err)
	}
	received, err := DecodeResult(&record)
	if err != nil {
		t.Fatalf("decode owner record: %v", err)
	}
	return received
}

func TestControlOwnerRejectsExitRecordWithoutNaturalCompletion(t *testing.T) {
	for name, record := range map[string]Result{
		"not started":   {ExitCode: -1, ErrorMessage: "exit", ErrorKind: "exit"},
		"no exit code":  {Started: true, PID: 42, ExitCode: -1, ErrorMessage: "exit", ErrorKind: "exit"},
		"zero exitcode": {Started: true, PID: 42, ExitCode: 0, ErrorMessage: "exit", ErrorKind: "exit"},
	} {
		if _, err := DecodeResult(&record); !errors.Is(err, protocol.ErrConfiguration) {
			t.Errorf("%s: owner exit record accepted: %v", name, err)
		}
	}
}
