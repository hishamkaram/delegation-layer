package inputs_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/inputmanifest"
	remoteinputs "github.com/hishamkaram/delegation-layer/internal/remote/payload/inputs"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/inputs/binding"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/transferfixture"
	remotesnapshot "github.com/hishamkaram/delegation-layer/internal/remote/payload/snapshot"
	remoteupload "github.com/hishamkaram/delegation-layer/internal/remote/payload/upload"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	filemanifest "github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// stagedInputs is a destination whose inputs were uploaded and committed.
type stagedInputs struct {
	destination *taskdir.Store
	intent      remoteprotocol.Intent
	digest      string
	commit      remoteprotocol.Request
	identity    remoteprotocol.Response
	journal     string
}

func newStagedInputs(t *testing.T) stagedInputs {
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
	t.Cleanup(func() {
		if closeErr := snapshot.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	intent := transferfixture.Intent(t, origin, destination, id, manifest)
	if _, err = remoteupload.UploadInputs(ctx, remote.Coordinator{Exchange: transferfixture.NewExchange(destination, false)}, intent, manifest, snapshot); err != nil {
		t.Fatal(err)
	}
	digest := transferfixture.MustDigest(t, intent)
	commit := remoteprotocol.Request{Version: 1, Operation: remoteprotocol.StageCommit, TaskID: id, IntentSHA256: digest, Expected: &intent.Destination, Root: destination.Root, Transfer: &remoteprotocol.TransferRequest{Selector: "inputs"}}
	return stagedInputs{
		destination: destination, intent: intent, digest: digest, commit: commit,
		identity: remoteprotocol.Response{Version: remoteprotocol.ProtocolVersion, Identity: intent.Destination},
		journal:  filepath.Join(destination.Root, "remote-inputs", id),
	}
}

// replaceRecord swaps a journal record for value, as a different winner.
func (s stagedInputs) replaceRecord(t *testing.T, name string, value any) {
	t.Helper()
	ctx := transferbudget.Context(t)
	journal, err := s.destination.OpenRemoteInputJournalContext(ctx, s.intent.TaskID, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(s.journal, name)); err == nil {
		_, err = journal.PutContext(ctx, name, value)
	}
	if err = errors.Join(err, journal.Close()); err != nil {
		t.Fatal(err)
	}
}

func (s stagedInputs) stage(t *testing.T, request remoteprotocol.Request) error {
	t.Helper()
	ctx := transferbudget.Context(t)
	response, err := remoteinputs.Stage(ctx, s.destination, request, s.identity)
	if err != nil && response.Transfer != nil {
		t.Errorf("stage returned receipt %+v beside its refusal %v", response.Transfer, err)
	}
	return err
}

// A stage request of another intent conflicts with the recorded owner only
// once that owner is proven.
func TestStageOwnerConflictIsReportedOnlyOnceProven(t *testing.T) {
	staged := newStagedInputs(t)
	other := staged.commit
	other.IntentSHA256 = strings.Repeat("f", 64)
	prooffixture.AssertVerdict(t, staged.destination, staged.journal, task.ErrRequestConflict, func() error {
		return staged.stage(t, other)
	})
}

// A manifest whose entries do not match its ready digest is refused only once
// the manifest records are proven.
func TestStageManifestMismatchIsReportedOnlyOnceProven(t *testing.T) {
	staged := newStagedInputs(t)
	staged.replaceRecord(t, "manifest-ready.json", inputmanifest.Start{SHA256: strings.Repeat("f", 64), Count: 1})
	prooffixture.AssertVerdict(t, staged.destination, staged.journal, taskfault.ErrIdentityMismatch, func() error {
		return staged.stage(t, staged.commit)
	})
}

// Admission refuses staged inputs of another intent only once the stage owner
// and readiness are proven.
func TestStagedInputsMismatchIsReportedOnlyOnceProven(t *testing.T) {
	ctx := transferbudget.Context(t)
	staged := newStagedInputs(t)
	moved := staged.intent
	moved.RemoteCwd += "-elsewhere"
	attempts := map[string]func() error{
		"another intent": func() error {
			return binding.VerifyInputs(ctx, staged.destination, staged.intent, strings.Repeat("f", 64))
		},
		"another workspace": func() error {
			return binding.VerifyInputs(ctx, staged.destination, moved, staged.digest)
		},
	}
	for name, attempt := range attempts {
		t.Run(name, func(t *testing.T) {
			prooffixture.AssertVerdict(t, staged.destination, staged.journal, taskfault.ErrIdentityMismatch, attempt)
		})
	}
}

// Staged inputs whose owner record is gone are never adopted: a manifest
// begin over them is an evidence fault, reported only once the staged
// records it found are proven.
func TestStageAdoptionRefusalIsReportedOnlyOnceProven(t *testing.T) {
	staged := newStagedInputs(t)
	if err := os.Remove(filepath.Join(staged.journal, "stage-owner.json")); err != nil {
		t.Fatal(err)
	}
	manifest := filemanifest.Manifest{Entries: []filemanifest.Entry{}}
	begin := remoteprotocol.Request{Version: 1, Operation: remoteprotocol.StageBegin, TaskID: staged.intent.TaskID, IntentSHA256: staged.digest, Expected: &staged.intent.Destination, Root: staged.destination.Root, Transfer: &remoteprotocol.TransferRequest{Selector: "manifest"}, Manifest: &manifest}
	prooffixture.AssertVerdict(t, staged.destination, staged.journal, task.ErrEvidenceFault, func() error {
		return staged.stage(t, begin)
	})
	if _, err := os.Lstat(filepath.Join(staged.journal, "stage-owner.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stage owner bound over unowned staged inputs: %v", err)
	}
}
