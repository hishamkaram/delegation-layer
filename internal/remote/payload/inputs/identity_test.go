package inputs_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote"
	remoteinputs "github.com/hishamkaram/delegation-layer/internal/remote/payload/inputs"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/inputs/binding"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/transferfixture"
	remotesnapshot "github.com/hishamkaram/delegation-layer/internal/remote/payload/snapshot"
	remoteupload "github.com/hishamkaram/delegation-layer/internal/remote/payload/upload"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	supervisorfixturestore "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/store"
)

func TestRemoteStageIdentityCannotReplaceReadyInput(t *testing.T) {
	ctx := transferbudget.Context(t)
	origin := supervisorfixtureinspection.NewInspectionStore(t)
	destination := supervisorfixtureinspection.NewInspectionStore(t)
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "input.txt"), []byte("retained"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("c", 32)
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
	coordinator := remote.Coordinator{Exchange: transferfixture.NewExchange(destination, false)}
	cwd, err := remoteupload.UploadInputs(ctx, coordinator, intent, manifest, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	before := supervisorfixturestore.SnapshotStore(t, destination.Root)
	wrong := remoteprotocol.Request{Version: 1, TaskID: id, IntentSHA256: strings.Repeat("e", 64), Expected: &intent.Destination, Root: destination.Root, Transfer: &remoteprotocol.TransferRequest{Selector: "manifest"}, Manifest: &manifest}
	for _, operation := range []remoteprotocol.Operation{remoteprotocol.StageBegin, remoteprotocol.StageChunk, remoteprotocol.StageCommit} {
		wrong.Operation = operation
		if operation == remoteprotocol.StageChunk {
			wrong.Transfer = &remoteprotocol.TransferRequest{Selector: "input:input.txt", Offset: 0, Length: 1}
			wrong.Data = []byte("x")
		}
		if operation == remoteprotocol.StageCommit {
			wrong.Transfer = &remoteprotocol.TransferRequest{Selector: "inputs"}
			wrong.Data = nil
		}
		if _, err = remoteinputs.Stage(ctx, destination, wrong, remoteprotocol.Response{}); err == nil {
			t.Fatalf("different stage owner accepted for %s", operation)
		}
	}
	if !reflect.DeepEqual(before, supervisorfixturestore.SnapshotStore(t, destination.Root)) {
		t.Fatal("different intent changed stage journal")
	}
	content, err := os.ReadFile(filepath.Join(cwd, "input.txt"))
	if err != nil || string(content) != "retained" {
		t.Fatalf("ready bytes changed: %q %v", content, err)
	}
	if err = binding.VerifyInputs(ctx, destination, intent, strings.Repeat("e", 64)); err == nil {
		t.Fatal("different intent verified staged inputs")
	}
}

func TestRemoteStageMissingOwnerCannotAdoptRetainedBytes(t *testing.T) {
	ctx := transferbudget.Context(t)
	origin := supervisorfixtureinspection.NewInspectionStore(t)
	destination := supervisorfixtureinspection.NewInspectionStore(t)
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "input.txt"), []byte("retained"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("d", 32)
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
	ownerPath := filepath.Join(destination.Root, "remote-inputs", id, "stage-owner.json")
	if err = os.Remove(ownerPath); err != nil {
		t.Fatal(err)
	}
	before := supervisorfixturestore.SnapshotStore(t, destination.Root)
	request := remoteprotocol.Request{Version: 1, Operation: remoteprotocol.StageBegin, IntentSHA256: strings.Repeat("e", 64), Root: destination.Root, TaskID: id, Expected: &intent.Destination, Manifest: &manifest, Transfer: &remoteprotocol.TransferRequest{Selector: "manifest"}}
	if _, err = remoteinputs.Stage(ctx, destination, request, remoteprotocol.Response{}); err == nil {
		t.Fatal("retained bytes adopted after owner deletion")
	}
	if !reflect.DeepEqual(before, supervisorfixturestore.SnapshotStore(t, destination.Root)) {
		t.Fatal("owner deletion replay changed journal")
	}
}
