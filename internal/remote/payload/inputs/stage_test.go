package inputs_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote"
	remoteinputs "github.com/hishamkaram/delegation-layer/internal/remote/payload/inputs"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/transferfixture"
	remotesnapshot "github.com/hishamkaram/delegation-layer/internal/remote/payload/snapshot"
	remoteupload "github.com/hishamkaram/delegation-layer/internal/remote/payload/upload"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	remotewire "github.com/hishamkaram/delegation-layer/internal/remote/wire"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Staged bytes are written outside the journal on the stage owner and
// manifest the journal holds. With those unproven the chunk is refused before
// any byte is written, and it is accepted once the barrier succeeds.
func TestRemoteStageProvesItsJournalBeforeWritingBytes(t *testing.T) {
	ctx := transferbudget.Context(t)
	origin := supervisorfixtureinspection.NewInspectionStore(t)
	destination := supervisorfixtureinspection.NewInspectionStore(t)
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "input.txt"), []byte("staged"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("b", 32)
	manifest, snapshot, err := remotesnapshot.PrepareSnapshot(ctx, origin, id, source, []string{"input.txt"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := snapshot.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	intent := transferfixture.Intent(t, origin, destination, id, manifest)
	begin := remoteprotocol.Request{Version: 1, Operation: remoteprotocol.StageBegin, TaskID: id, IntentSHA256: strings.Repeat("e", 64), Expected: &intent.Destination, Root: destination.Root, Transfer: &remoteprotocol.TransferRequest{Selector: "manifest"}, Manifest: &manifest}
	if _, err = remoteinputs.Stage(ctx, destination, begin, remoteprotocol.Response{}); err != nil {
		t.Fatal(err)
	}
	chunk := begin
	chunk.Operation, chunk.Manifest = remoteprotocol.StageChunk, nil
	chunk.Transfer = &remoteprotocol.TransferRequest{Selector: "input:input.txt", Offset: 0, Length: 6}
	chunk.Data = []byte("staged")

	fault := prooffixture.NewBarrier(filepath.Join(destination.Root, "remote-inputs", id), true)
	destination.SetFaultInjector(fault)
	t.Cleanup(func() { destination.SetFaultInjector(nil) })
	inputs, err := remotedata.Path(chunk.StorageLayout, destination.Root, destination.RootID, id, remotedata.Inputs)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = remoteinputs.Stage(ctx, destination, chunk, remoteprotocol.Response{}); !errors.Is(err, prooferr.ErrUncertainDurability) || fault.Refused() == 0 {
		t.Fatalf("chunk over an unproven stage journal = %v after %d refused proofs, want uncertain durability from a refused proof", err, fault.Refused())
	}
	if _, statErr := os.Lstat(inputs); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("chunk opened its staged bytes at %s before its journal was proven: %v", inputs, statErr)
	}
	fault.Disarm()
	response, err := remoteinputs.Stage(ctx, destination, chunk, remoteprotocol.Response{})
	if err != nil || response.Transfer == nil || response.Transfer.Offset != 6 {
		t.Fatalf("chunk over a proven stage journal = %+v, %v; want offset 6", response.Transfer, err)
	}
}

// A replayed commit answers from the existing readiness record. Its receipt
// rests on that record, so with the transaction's final proof failing the
// response carries no completed transfer, on the wire as well; a retry over
// a proven journal returns the receipt.
func TestRemoteStageCommitReplayReturnsNoReceiptOverAnUnprovenReadiness(t *testing.T) {
	ctx := transferbudget.Context(t)
	destination, commit, identity := committedStageReplay(t)
	id := commit.TaskID
	// A successful replay counts this journal's barriers; the transaction's
	// final proof is the last of them, so every earlier one is permitted.
	fault := prooffixture.NewFinalBarrier(filepath.Join(destination.Root, "remote-inputs", id))
	destination.SetFaultInjector(fault)
	t.Cleanup(func() { destination.SetFaultInjector(nil) })
	if response, replayErr := remoteinputs.Stage(ctx, destination, commit, identity); replayErr != nil || response.Transfer == nil || !response.Transfer.Complete || fault.Barriers() < 2 {
		t.Fatalf("commit replay = %+v, %v with %d barriers; want the completed receipt after a stage and a final proof", response.Transfer, replayErr, fault.Barriers())
	}
	fault.ArmLast()
	response, err := remoteinputs.Stage(ctx, destination, commit, identity)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || fault.Refused() != 1 || response.Transfer != nil || response.Identity != identity.Identity {
		t.Fatalf("commit replay over an unproven readiness = %+v, %v after %d refused proofs; want uncertain durability, the identity and no receipt", response, err, fault.Refused())
	}
	var wire bytes.Buffer
	if err = (remotewire.Framer{Writer: &wire}).WriteResponse(response); err != nil {
		t.Fatal(err)
	}
	decoded, err := (remotewire.Framer{Reader: &wire}).ReadResponse()
	if err != nil || decoded.Transfer != nil {
		t.Fatalf("decoded commit replay = %+v, %v; want no receipt", decoded.Transfer, err)
	}
	fault.Disarm()
	response, err = remoteinputs.Stage(ctx, destination, commit, identity)
	if err != nil || response.Transfer == nil || !response.Transfer.Complete {
		t.Fatalf("commit replay over a proven readiness = %+v, %v; want the completed receipt", response.Transfer, err)
	}
}

// committedStageReplay uploads and commits inputs, and returns the commit
// request that replays that readiness.
func committedStageReplay(t *testing.T) (*taskdir.Store, remoteprotocol.Request, remoteprotocol.Response) {
	t.Helper()
	ctx := transferbudget.Context(t)
	origin := supervisorfixtureinspection.NewInspectionStore(t)
	destination := supervisorfixtureinspection.NewInspectionStore(t)
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "input.txt"), []byte("staged"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("b", 32)
	manifest, snapshot, err := remotesnapshot.PrepareSnapshot(ctx, origin, id, source, []string{"input.txt"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := snapshot.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	intent := transferfixture.Intent(t, origin, destination, id, manifest)
	if _, err = remoteupload.UploadInputs(ctx, remote.Coordinator{Exchange: transferfixture.NewExchange(destination, false)}, intent, manifest, snapshot); err != nil {
		t.Fatal(err)
	}
	commit := remoteprotocol.Request{Version: 1, Operation: remoteprotocol.StageCommit, TaskID: id, IntentSHA256: transferfixture.MustDigest(t, intent), Expected: &intent.Destination, Root: destination.Root, Transfer: &remoteprotocol.TransferRequest{Selector: "inputs"}}
	return destination, commit, remoteprotocol.Response{Version: remoteprotocol.ProtocolVersion, Identity: intent.Destination}
}
