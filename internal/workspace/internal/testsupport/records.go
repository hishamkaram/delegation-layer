// Package testsupport shares record fixtures and proof assertions across workspace journal tests.
package testsupport

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
)

func ID(character byte) string  { return strings.Repeat(string(testHex(character)), 32) }
func SHA(character byte) string { return strings.Repeat(string(testHex(character)), 64) }

func testHex(character byte) byte {
	return "0123456789abcdef"[int(character)%16]
}

func SubjectFor(character byte) usecontract.Subject {
	return usecontract.Subject{Kind: usecontract.SubjectOperation, ID: ID(character), SHA256: SHA(character)}
}

func NativeCaptureClosure(termination, workerWait string) func(*capturecontract.CaptureReceipt) {
	return func(receipt *capturecontract.CaptureReceipt) {
		receipt.TerminationSHA256, receipt.WorkerWaitSHA256 = termination, workerWait
	}
}

func PreviousBootCaptureClosure(termination string) func(*capturecontract.CaptureReceipt) {
	return func(receipt *capturecontract.CaptureReceipt) {
		receipt.LifetimeClosure, receipt.TerminationSHA256 = lifetimeclosure.LifetimeClosureLegacyPreviousBoot, termination
	}
}

// AssertRecordBytes compares the durable file with the record's exact
// canonical JSON encoding.
func AssertRecordBytes[Record any](t *testing.T, path string, record Record) {
	t.Helper()
	want, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("%s=%s err=%v, want %s", filepath.Base(path), got, err, want)
	}
}
