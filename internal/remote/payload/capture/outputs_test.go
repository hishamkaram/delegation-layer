package capture

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/capture/internal/window"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/capturerecord"
	remotedownload "github.com/hishamkaram/delegation-layer/internal/remote/payload/download"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/taskfixture"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	filereceipt "github.com/hishamkaram/delegation-layer/internal/remotefiles/capture/receipt"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

func newRemoteCaptureTask(t *testing.T) (*taskdir.Store, *taskdir.TaskDir, *taskspec.TaskRecord) {
	t.Helper()
	store, seed, original := lifecyclefixture.NewAppTestTask(t, false)
	_, meta, err := seed.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	request := *original
	request.TaskID = strings.Repeat("a", 32)
	request.Remote = &taskremote.RemoteBinding{OriginRootID: strings.Repeat("b", 32), IntentSHA256: strings.Repeat("c", 64), OutputPaths: []string{"missing", "result.txt"}}
	metadata := *meta
	metadata.TaskID = request.TaskID
	metadata.SpecSHA256 = ""
	td, err := store.CreateTask(request.TaskID, &request, []byte("brief"), &metadata)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := td.Close(); err != nil {
			t.Error(err)
		}
	})
	return store, td, &request
}

func TestRemoteCaptureRequiresCanonicalClosureBeforeWriting(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, td, request := newRemoteCaptureTask(t)
	if _, err := CaptureOutputs(ctx, store, td); !errors.Is(err, guardianclosure.ErrProofPending) {
		t.Fatalf("capture without closure: %v", err)
	}
	if _, err := store.OpenRemoteCaptureContext(ctx, request.TaskID, false); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("capture state created before closure: %v", err)
	}
}

func TestRemoteCapturePersistsSelectedBytesAndReadsWithoutSource(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, td, request := newRemoteCaptureTask(t)
	if err := os.WriteFile(filepath.Join(request.CanonicalCwd, "result.txt"), []byte("sealed output"), 0o600); err != nil {
		t.Fatal(err)
	}
	taskfixture.SeedClosure(t, td)
	receipt, err := CaptureOutputs(ctx, store, td)
	if err != nil {
		t.Fatal(err)
	}
	if len(receipt.Files) != 2 || receipt.Files[0].Status != "absent" || receipt.Files[1].Status != "captured" {
		t.Fatalf("receipt=%+v", receipt)
	}
	if err = os.Remove(filepath.Join(request.CanonicalCwd, "result.txt")); err != nil {
		t.Fatal(err)
	}
	stateRoot, err := os.OpenRoot(store.Root)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := capturerecord.ReadCapturePassive(ctx, stateRoot, store.RootID, request.TaskID)
	if err = errors.Join(err, stateRoot.Close()); err != nil {
		t.Fatal(err)
	}
	if saved.CapturedAt != receipt.CapturedAt || saved.Files[1].Entry.SHA256 != receipt.Files[1].Entry.SHA256 {
		t.Fatalf("changed receipt=%+v", saved)
	}
	repeated, err := CaptureOutputs(ctx, store, td)
	if err != nil {
		t.Fatal(err)
	}
	if repeated.Files[1].Status != "captured" {
		t.Fatal("recovery reread mutable source")
	}
}

func TestCaptureDownloadRefusesLinkedArtifactAndResumes(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, td, request := newRemoteCaptureTask(t)
	const data = "sealed output"
	if err := os.WriteFile(filepath.Join(request.CanonicalCwd, "result.txt"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	taskfixture.Complete(t, td)
	if _, err := CaptureOutputs(ctx, store, td); err != nil {
		t.Fatal(err)
	}
	outputs, err := remotedata.Path(request.Remote.StorageLayout, store.Root, store.RootID, request.TaskID, remotedata.Outputs)
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(outputs, "alias")
	if err = os.Link(filepath.Join(outputs, "result.txt"), alias); err != nil {
		t.Fatal(err)
	}
	reader := taskfixture.Reader(t, store)
	download := remoteprotocol.Request{
		Operation: remoteprotocol.Download, Root: store.Root, TaskID: request.TaskID, IntentSHA256: request.Remote.IntentSHA256,
		Expected: &remoteprotocol.Identity{RootID: store.RootID}, Transfer: &remoteprotocol.TransferRequest{Selector: "output:result.txt", Length: int64(len(data))},
	}
	response := remotedownload.Download(ctx, reader, download, remoteprotocol.Response{})
	if response.Failure == nil || response.Failure.Code != "download_failed" || response.Transfer != nil || len(response.Data) != 0 {
		t.Fatalf("linked capture download: failure=%+v transfer=%+v bytes=%d", response.Failure, response.Transfer, len(response.Data))
	}
	if err = os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	response = remotedownload.Download(ctx, reader, download, remoteprotocol.Response{})
	if response.Failure != nil || response.Transfer == nil || !response.Transfer.Complete || string(response.Data) != data {
		t.Fatalf("recovered capture download: failure=%+v transfer=%+v bytes=%q", response.Failure, response.Transfer, response.Data)
	}
}

func TestRemoteCaptureDirectoryRejectsSymlink(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "state")
	target := t.TempDir()
	if err := os.Symlink(target, filepath.Join(base, ".state.remote-outputs")); err != nil {
		t.Fatal(err)
	}
	if _, err := remotedata.Open(taskremote.RemoteDataLegacy, root, strings.Repeat("a", 32), strings.Repeat("b", 32), remotedata.Outputs, true); err == nil {
		t.Fatal("symlink capture directory accepted")
	}
}

func TestRemoteCaptureRejectsUnsafeFileAndContinues(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, td, request := newRemoteCaptureTask(t)
	if err := os.Symlink("result.txt", filepath.Join(request.CanonicalCwd, "missing")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(request.CanonicalCwd, "result.txt"), []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	taskfixture.SeedClosure(t, td)
	receipt, err := CaptureOutputs(ctx, store, td)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Files[0].Status != "rejected" || receipt.Files[1].Status != "captured" {
		t.Fatalf("capture blocked later file: %+v", receipt)
	}
	if receipt.Files[1].CapturedAt == "" || receipt.CompletedAt == "" {
		t.Fatal("actual capture timing missing")
	}
	if err = os.RemoveAll(request.CanonicalCwd); err != nil {
		t.Fatal(err)
	}
	repeated, err := CaptureOutputs(ctx, store, td)
	if err != nil || repeated.CompletedAt != receipt.CompletedAt {
		t.Fatalf("complete capture reread deleted cwd: %+v %v", repeated, err)
	}
}

func TestRemoteCaptureDeadlinePublishesTerminalDisposition(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, _, request := newRemoteCaptureTask(t)
	journal, err := store.OpenRemoteCaptureContext(ctx, request.TaskID, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := journal.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	expired, cancel := context.WithCancel(ctx)
	cancel()
	var receipt filereceipt.Receipt
	err = journal.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		return captureRemoteTransaction(expired, store, request, tx, &receipt)
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range receipt.Files {
		if file.Status != "incomplete" || file.Reason != "capture_deadline" {
			t.Fatalf("deadline not terminal: %+v", file)
		}
	}
	var complete capturerecord.Start
	if err = readControlRecord(journal, "complete.json", &complete); err != nil || complete.CompletedAt == "" {
		t.Fatalf("completion not durable: %+v %v", complete, err)
	}
}

func TestRemoteCaptureRecoveryDoesNotRenewDeadline(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, _, request := newRemoteCaptureTask(t)
	if err := os.WriteFile(filepath.Join(request.CanonicalCwd, "result.txt"), []byte("must not read"), 0o600); err != nil {
		t.Fatal(err)
	}
	journal, err := store.OpenRemoteCaptureContext(ctx, request.TaskID, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := journal.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	began := time.Now().Add(-time.Hour).UTC()
	start := capturerecord.Start{Provenance: filereceipt.Provenance{OriginRootID: request.Remote.OriginRootID, RootID: request.RootID, TaskID: request.TaskID}, CapturedAt: began.Format(time.RFC3339Nano), Deadline: began.Add(window.Budget).Format(time.RFC3339Nano), Count: len(request.Remote.OutputPaths)}
	if _, err = journal.PutContext(ctx, "started.json", start); err != nil {
		t.Fatal(err)
	}
	var receipt filereceipt.Receipt
	err = journal.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		return captureRemoteTransaction(ctx, store, request, tx, &receipt)
	})
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Files[1].Status != "incomplete" || receipt.Files[1].Entry != nil {
		t.Fatalf("recovery renewed capture budget: %+v", receipt)
	}
}

func TestRemoteCaptureDestinationUnavailableIsIncomplete(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, td, request := newRemoteCaptureTask(t)
	if err := os.WriteFile(filepath.Join(request.CanonicalCwd, "result.txt"), []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(filepath.Dir(store.Root), "."+filepath.Base(store.Root)+".remote-outputs")); err != nil {
		t.Fatal(err)
	}
	taskfixture.SeedClosure(t, td)
	receipt, err := CaptureOutputs(ctx, store, td)
	if err != nil {
		t.Fatal(err)
	}
	if file := receipt.Files[1]; file.Status != "incomplete" || file.Reason != "destination_unavailable" || file.Entry != nil {
		t.Fatalf("destination fault rejected source: %+v", file)
	}
}

// lifetimeBarrierFault fails the barrier of one lifetime record directory.
type lifetimeBarrierFault struct {
	faultfixture.BaseFaultInjector

	target string
}

func (f *lifetimeBarrierFault) OnDirBarrier(path string) error {
	if path == f.target {
		return errors.New("injected lifetime directory barrier failure")
	}
	return nil
}

// Capture publishes outputs on the closure, so it requires a durable closure:
// one whose records a crash could still remove writes no capture state.
func TestRemoteCaptureRequiresDurableClosureBeforeWriting(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, td, request := newRemoteCaptureTask(t)
	taskfixture.SeedClosure(t, td)
	store.SetFaultInjector(&lifetimeBarrierFault{target: filepath.Join(td.Dir, "lifetime")})
	_, err := CaptureOutputs(ctx, store, td)
	store.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("capture over an unacknowledged closure = %v, want uncertain durability", err)
	}
	if _, err = store.OpenRemoteCaptureContext(ctx, request.TaskID, false); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("capture state created before the closure was durable: %v", err)
	}
}
