package capture

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	artifactcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
)

// TestCaptureClosureKeepsHistoricalErrorOrder pins the capture-specific
// closure decisions: a never-launched closure checks its unavailable status,
// reason, candidate and artifacts before its digests, and every other closure
// shape keeps its historical classification.
func TestCaptureClosureKeepsHistoricalErrorOrder(t *testing.T) {
	digest, malformed := journaltest.SHA('a'), "not-a-digest"
	notLaunched := func(receipt *capturecontract.CaptureReceipt) {
		receipt.Status, receipt.ReasonCode = "unavailable", "capture_not_launched"
	}
	captured := func(receipt *capturecontract.CaptureReceipt) { receipt.Status = "captured" }
	cases := []struct {
		name    string
		closure func(*capturecontract.CaptureReceipt)
		status  func(*capturecontract.CaptureReceipt)
		want    string
	}{
		{name: "native", closure: journaltest.NativeCaptureClosure(digest, digest), status: captured, want: "valid"},
		{name: "native missing worker wait", closure: journaltest.NativeCaptureClosure(digest, ""), status: captured, want: "other"},
		{name: "unlaunched", closure: unlaunchedCaptureClosure(digest), status: notLaunched, want: "valid"},
		{name: "unlaunched captured", closure: unlaunchedCaptureClosure(digest), status: captured, want: "identity"},
		{name: "unlaunched malformed and captured", closure: unlaunchedCaptureClosure(malformed), status: captured, want: "identity"},
		{name: "unlaunched malformed", closure: unlaunchedCaptureClosure(malformed), status: notLaunched, want: "other"},
		{name: "unlaunched with termination", closure: func(receipt *capturecontract.CaptureReceipt) {
			receipt.UnlaunchedSHA256, receipt.TerminationSHA256 = digest, digest
		}, status: notLaunched, want: "identity"},
		{name: "unlaunched with artifact", closure: func(receipt *capturecontract.CaptureReceipt) {
			receipt.UnlaunchedSHA256, receipt.Artifacts = digest, []artifactcontract.Artifact{{Name: "diff.patch", Omitted: "limit"}}
		}, status: notLaunched, want: "identity"},
		{name: "unregistered", closure: unregisteredCaptureClosure(digest), status: notLaunched, want: "valid"},
		{name: "unregistered malformed and captured", closure: unregisteredCaptureClosure(malformed), status: captured, want: "identity"},
		{name: "unregistered malformed", closure: unregisteredCaptureClosure(malformed), status: notLaunched, want: "other"},
		{name: "unregistered with termination", closure: func(receipt *capturecontract.CaptureReceipt) {
			unregisteredCaptureClosure(digest)(receipt)
			receipt.TerminationSHA256 = digest
		}, status: notLaunched, want: "identity"},
		{name: "previous boot captured", closure: journaltest.PreviousBootCaptureClosure(digest), status: captured, want: "valid"},
		{name: "previous boot malformed", closure: journaltest.PreviousBootCaptureClosure(malformed), status: captured, want: "other"},
		{name: "previous boot with worker wait", closure: func(receipt *capturecontract.CaptureReceipt) {
			journaltest.PreviousBootCaptureClosure(digest)(receipt)
			receipt.WorkerWaitSHA256 = digest
		}, status: captured, want: "identity"},
		{name: "open", closure: kindCaptureClosure(lifetimeclosure.LifetimeClosureOpen), status: notLaunched, want: "enum"},
		{name: "registered native", closure: kindCaptureClosure(lifetimeclosure.LifetimeClosureRegisteredNative), status: captured, want: "enum"},
		{name: "registered recovered", closure: kindCaptureClosure(lifetimeclosure.LifetimeClosureRegisteredRecovered), status: captured, want: "enum"},
		{name: "unknown", closure: kindCaptureClosure("closed"), status: notLaunched, want: "enum"},
	}
	for _, testCase := range cases {
		receipt := capturecontract.CaptureReceipt{SchemaVersion: task.SchemaVersion, WorkspaceID: journaltest.ID('a'), OperationID: journaltest.ID('b'), Subject: journaltest.SubjectFor('c')}
		testCase.status(&receipt)
		testCase.closure(&receipt)
		if got := closureErrorClass(validateCaptureClosure(receipt)); got != testCase.want {
			t.Errorf("%s: closure class=%s, want %s", testCase.name, got, testCase.want)
		}
	}
}

func unlaunchedCaptureClosure(unlaunched string) func(*capturecontract.CaptureReceipt) {
	return func(receipt *capturecontract.CaptureReceipt) { receipt.UnlaunchedSHA256 = unlaunched }
}

func unregisteredCaptureClosure(workerWait string) func(*capturecontract.CaptureReceipt) {
	return func(receipt *capturecontract.CaptureReceipt) {
		receipt.LifetimeClosure, receipt.WorkerWaitSHA256 = lifetimeclosure.LifetimeClosureUnregisteredRecovered, workerWait
	}
}

func kindCaptureClosure(kind lifetimeclosure.LifetimeClosureKind) func(*capturecontract.CaptureReceipt) {
	return func(receipt *capturecontract.CaptureReceipt) {
		receipt.LifetimeClosure, receipt.TerminationSHA256, receipt.WorkerWaitSHA256 = kind, journaltest.SHA('d'), journaltest.SHA('e')
	}
}

func closureErrorClass(err error) string {
	switch {
	case err == nil:
		return "valid"
	case errors.Is(err, taskfault.ErrInvalidEnum):
		return "enum"
	case errors.Is(err, taskfault.ErrIdentityMismatch):
		return "identity"
	default:
		return "other"
	}
}
