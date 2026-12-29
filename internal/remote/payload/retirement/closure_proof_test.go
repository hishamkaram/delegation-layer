package retirement

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	remotecapture "github.com/hishamkaram/delegation-layer/internal/remote/payload/capture"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/transferfixture"
	remotesnapshot "github.com/hishamkaram/delegation-layer/internal/remote/payload/snapshot"
	remotetombstone "github.com/hishamkaram/delegation-layer/internal/remote/payload/tombstone"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// retirementWitness is one record directory an applied retirement reads
// before it deletes bytes.
type retirementWitness struct {
	name      string
	directory string
}

func taskRetirementWitnesses(root string, td *taskdir.TaskDir) []retirementWitness {
	return []retirementWitness{
		{"terminal records", td.Dir},
		{"lifetime closure", filepath.Join(td.Dir, "lifetime")},
		{"capture receipt", filepath.Join(root, "remote-captures", td.TaskID)},
	}
}

// requireRetirementProvesWitnesses fails each witness's proof in turn. A
// preview over the unproven record reports it and issues no barrier. An apply
// refuses with uncertain durability and leaves the bytes, checked by present,
// and no tombstone. With every proof succeeding the same apply retires them.
func requireRetirementProvesWitnesses(t *testing.T, store *taskdir.Store, id string, role remotedata.Role, witnesses []retirementWitness, present func(*testing.T)) {
	t.Helper()
	ctx := transferbudget.Context(t)
	reader := taskfixture.Reader(t, store)
	for _, witness := range witnesses {
		fault := prooffixture.NewBarrier(witness.directory, true)
		reader.SetFaultInjector(fault)
		preview, err := PreviewRetirement(ctx, reader, id, role)
		if err != nil || !preview.Retirable || len(preview.Blockers) != 0 || fault.Barriers() != 0 {
			t.Fatalf("%s: preview = %+v, %v after %d barriers; want retirable and no barrier", witness.name, preview, err, fault.Barriers())
		}
		report, err := applyRetirement(ctx, store, reader, id, role)
		if !errors.Is(err, prooferr.ErrUncertainDurability) || report.Applied || fault.Refused() != 1 {
			t.Fatalf("%s: apply over an unproven record = %+v, %v after %d refused proofs; want uncertain durability from one", witness.name, report, err, fault.Refused())
		}
		if _, retired, readErr := remotetombstone.ReadRetirement(ctx, reader, id, role); readErr != nil || retired {
			t.Fatalf("%s: tombstone published over an unproven record: retired=%v %v", witness.name, retired, readErr)
		}
		present(t)
	}
	reader.SetFaultInjector(nil)
	if report, err := applyRetirement(ctx, store, reader, id, role); err != nil || !report.Applied {
		t.Fatalf("apply over proven records = %+v, %v; want applied", report, err)
	}
}

// Applying a retirement deletes a destination task's remote bytes on its
// terminal records, its closure and its capture receipt, so each is proven
// durable first. A preview reads the same records and syncs nothing.
func TestRetirementApplyProvesOwnTaskRecordsAndPreviewSyncsNothing(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, seed, original := lifecyclefixture.NewAppTestTask(t, false)
	_, meta, err := seed.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	req := *original
	req.TaskID = strings.Repeat("d", 32)
	req.Remote = &taskremote.RemoteBinding{StorageLayout: taskremote.RemoteDataOrganized, OriginRootID: strings.Repeat("b", 32), IntentSHA256: strings.Repeat("c", 64), OutputPaths: []string{"result.txt"}}
	meta.TaskID, meta.SpecSHA256 = req.TaskID, ""
	td, err := store.CreateTask(req.TaskID, &req, []byte("brief"), meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if e := td.Close(); e != nil {
			t.Error(e)
		}
	})
	if err = os.WriteFile(filepath.Join(req.CanonicalCwd, "result.txt"), []byte("selected result"), 0o600); err != nil {
		t.Fatal(err)
	}
	taskfixture.Complete(t, td)
	if _, err = remotecapture.CaptureOutputs(ctx, store, td); err != nil {
		t.Fatal(err)
	}
	requireRetirementProvesWitnesses(t, store, req.TaskID, remotedata.Destination, taskRetirementWitnesses(store.Root, td), func(t *testing.T) {
		t.Helper()
		outputs, openErr := remotedata.Open(taskremote.RemoteDataOrganized, store.Root, store.RootID, req.TaskID, remotedata.Outputs, false)
		if openErr != nil {
			t.Fatalf("captured bytes deleted over an unproven record: %v", openErr)
		}
		if _, statErr := outputs.Stat("result.txt"); statErr != nil {
			t.Errorf("captured bytes deleted over an unproven record: %v", statErr)
		}
		if closeErr := outputs.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	assertRetirementFamiliesRemoved(t, store, req.TaskID)
}

// A consumer task in another root ran in the owner's managed workspace. Its
// records live in its own root, where the owner's retirement writes nothing,
// so no later barrier of the retirement covers them: the consumer's terminal
// records, closure and capture receipt are each proven before the owner's
// bytes are deleted.
func TestRetirementApplyProvesConsumerRecordsAndPreviewSyncsNothing(t *testing.T) {
	ctx := transferbudget.Context(t)
	owner, id := transferfixture.SentOrigin(t)
	consumer, seed, original := lifecyclefixture.NewAppTestTask(t, false)
	_, meta, err := seed.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	req := *original
	req.TaskID = strings.Repeat("b", 32)
	req.Remote = &taskremote.RemoteBinding{OriginRootID: strings.Repeat("e", 32), IntentSHA256: strings.Repeat("c", 64), OutputPaths: []string{"input"}}
	path, err := remotedata.Path(taskremote.RemoteDataOrganized, owner.Root, owner.RootID, id, remotedata.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	req.CanonicalCwd = filepath.Join(path, "workspace")
	use, err := consumer.BeginRemoteDataUse(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if e := use.Close(); e != nil {
			t.Error(e)
		}
	})
	if err = use.Register(ctx); err != nil {
		t.Fatal(err)
	}
	meta.TaskID, meta.SpecSHA256 = req.TaskID, ""
	td, err := consumer.CreateTask(req.TaskID, &req, []byte("brief"), meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if e := td.Close(); e != nil {
			t.Error(e)
		}
	})
	if err = use.Close(); err != nil {
		t.Fatal(err)
	}
	taskfixture.Complete(t, td)
	if _, err = remotecapture.CaptureOutputs(ctx, consumer, td); err != nil {
		t.Fatal(err)
	}
	requireRetirementProvesWitnesses(t, owner, id, remotedata.Origin, taskRetirementWitnesses(consumer.Root, td), func(t *testing.T) {
		t.Helper()
		_, snapshot, loadErr := remotesnapshot.LoadSnapshot(ctx, owner, id)
		if loadErr != nil {
			t.Fatalf("owner bytes deleted over an unproven consumer record: %v", loadErr)
		}
		if closeErr := snapshot.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if _, _, err = remotesnapshot.LoadSnapshot(ctx, owner, id); !errors.Is(err, taskdir.ErrRemoteDataRetired) {
		t.Fatalf("snapshot after the proven retirement = %v, want retired", err)
	}
}
