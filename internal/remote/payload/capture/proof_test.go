package capture

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/remote/payload/capture/internal/window"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/capturerecord"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	filereceipt "github.com/hishamkaram/delegation-layer/internal/remotefiles/capture/receipt"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func armCaptureProofFault(t *testing.T, store *taskdir.Store, id string) *prooffixture.Barrier {
	t.Helper()
	fault := prooffixture.NewBarrier(filepath.Join(store.Root, "remote-captures", id), true)
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	return fault
}

func requireNoCaptureRecord(t *testing.T, store *taskdir.Store, id, name string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(store.Root, "remote-captures", id, name)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s published over unproven capture records: %v", name, err)
	}
}

// A capture that finds its completion returns the receipt its caller settles
// on. A publisher can link the completion and stop before its barrier, so a
// repeated capture proves the completion and its file records: with the proof
// failing it returns no receipt, and a retry returns the same one.
func TestRemoteCaptureProvesACompletedReceiptBeforeReturningIt(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, td, request := newRemoteCaptureTask(t)
	if err := os.WriteFile(filepath.Join(request.CanonicalCwd, "result.txt"), []byte("sealed output"), 0o600); err != nil {
		t.Fatal(err)
	}
	taskfixture.SeedClosure(t, td)
	first, err := CaptureOutputs(ctx, store, td)
	if err != nil {
		t.Fatal(err)
	}
	fault := armCaptureProofFault(t, store, request.TaskID)
	refused, err := CaptureOutputs(ctx, store, td)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || !reflect.DeepEqual(refused, filereceipt.Receipt{}) || fault.Refused() == 0 {
		t.Fatalf("repeat over an unproven completion = %+v, %v after %d refused proofs; want uncertain durability and no receipt", refused, err, fault.Refused())
	}
	fault.Disarm()
	repeated, err := CaptureOutputs(ctx, store, td)
	if err != nil || !reflect.DeepEqual(repeated, first) {
		t.Fatalf("repeat over a proven completion = %+v, %v; want the first receipt", repeated, err)
	}
}

// A resumed capture adopts the saved start and then writes captured bytes
// outside the journal. With the start unproven nothing is captured: no output
// directory and no file record exist. A retry over a proven start captures.
func TestRemoteCaptureProvesAResumedStartBeforeCapturingBytes(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, td, request := newRemoteCaptureTask(t)
	if err := os.WriteFile(filepath.Join(request.CanonicalCwd, "result.txt"), []byte("sealed output"), 0o600); err != nil {
		t.Fatal(err)
	}
	taskfixture.SeedClosure(t, td)
	journal, err := store.OpenRemoteCaptureContext(ctx, request.TaskID, true)
	if err != nil {
		t.Fatal(err)
	}
	began := time.Now().UTC()
	start := capturerecord.Start{Provenance: filereceipt.Provenance{OriginRootID: request.Remote.OriginRootID, RootID: request.RootID, TaskID: request.TaskID}, CapturedAt: began.Format(time.RFC3339Nano), Deadline: began.Add(window.Budget).Format(time.RFC3339Nano), Count: len(request.Remote.OutputPaths)}
	_, err = journal.PutContext(ctx, "started.json", start)
	if err = errors.Join(err, journal.Close()); err != nil {
		t.Fatal(err)
	}
	outputs, err := remotedata.Path(request.Remote.StorageLayout, store.Root, store.RootID, request.TaskID, remotedata.Outputs)
	if err != nil {
		t.Fatal(err)
	}

	fault := armCaptureProofFault(t, store, request.TaskID)
	refused, err := CaptureOutputs(ctx, store, td)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || !reflect.DeepEqual(refused, filereceipt.Receipt{}) || fault.Refused() == 0 {
		t.Fatalf("resume over an unproven start = %+v, %v after %d refused proofs; want uncertain durability and no receipt", refused, err, fault.Refused())
	}
	if _, statErr := os.Lstat(outputs); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("capture opened its output bytes at %s before its start was proven: %v", outputs, statErr)
	}
	requireNoCaptureRecord(t, store, request.TaskID, "file-00000.json")
	fault.Disarm()
	receipt, err := CaptureOutputs(ctx, store, td)
	if err != nil || len(receipt.Files) != 2 || receipt.Files[1].Status != "captured" || receipt.CapturedAt != start.CapturedAt {
		t.Fatalf("resume over a proven start = %+v, %v; want the saved start's capture", receipt, err)
	}
}

// A resumed capture that retained every file record publishes its completion
// from them. With those records unproven no completion is published.
func TestRemoteCaptureProvesRetainedFilesBeforePublishingCompletion(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, td, request := newRemoteCaptureTask(t)
	if err := os.WriteFile(filepath.Join(request.CanonicalCwd, "result.txt"), []byte("sealed output"), 0o600); err != nil {
		t.Fatal(err)
	}
	taskfixture.SeedClosure(t, td)
	first, err := CaptureOutputs(ctx, store, td)
	if err != nil {
		t.Fatal(err)
	}
	// The state a crash leaves when it removes only the unbarriered completion.
	if err = os.Remove(filepath.Join(store.Root, "remote-captures", request.TaskID, "complete.json")); err != nil {
		t.Fatal(err)
	}
	fault := armCaptureProofFault(t, store, request.TaskID)
	refused, err := CaptureOutputs(ctx, store, td)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || !reflect.DeepEqual(refused, filereceipt.Receipt{}) || fault.Refused() == 0 {
		t.Fatalf("completion over unproven file records = %+v, %v after %d refused proofs; want uncertain durability and no receipt", refused, err, fault.Refused())
	}
	requireNoCaptureRecord(t, store, request.TaskID, "complete.json")
	fault.Disarm()
	receipt, err := CaptureOutputs(ctx, store, td)
	if err != nil || !reflect.DeepEqual(receipt.Files, first.Files) || receipt.CapturedAt != first.CapturedAt {
		t.Fatalf("completion over proven file records = %+v, %v; want the retained files", receipt, err)
	}
}
