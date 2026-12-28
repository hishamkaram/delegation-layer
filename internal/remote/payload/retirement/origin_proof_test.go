package retirement

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/transferfixture"
	remotesnapshot "github.com/hishamkaram/delegation-layer/internal/remote/payload/snapshot"
	remotetombstone "github.com/hishamkaram/delegation-layer/internal/remote/payload/tombstone"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// An origin's retirement publishes its tombstone on the send marker. The
// tombstone's own barrier comes after its link, so the marker is proven
// first: with that proof failing no tombstone is linked and the snapshot
// stays. A retry over a proven marker retires it.
func TestOriginRetirementProvesItsSendMarkerBeforeTheTombstone(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, id := transferfixture.SentOrigin(t)
	fault := prooffixture.ArmReference(t, store, id)
	report, err := Retire(ctx, store, id, remotedata.Origin, true)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || report.Applied || fault.Refused() == 0 {
		t.Fatalf("retirement over an unproven send marker = %+v, %v after %d refused proofs; want uncertain durability", report, err, fault.Refused())
	}
	fault.Disarm()
	if _, retired, readErr := remotetombstone.ReadRetirement(ctx, taskfixture.Reader(t, store), id, remotedata.Origin); readErr != nil || retired {
		t.Fatalf("tombstone linked over an unproven send marker: retired=%v %v", retired, readErr)
	}
	_, snapshot, err := remotesnapshot.LoadSnapshot(ctx, store, id)
	if err != nil {
		t.Fatalf("snapshot removed over an unproven send marker: %v", err)
	}
	if err = snapshot.Close(); err != nil {
		t.Fatal(err)
	}
	if report, err = Retire(ctx, store, id, remotedata.Origin, true); err != nil || !report.Applied {
		t.Fatalf("retirement over a proven send marker = %+v, %v; want applied", report, err)
	}
}

// cancelAtBarrier cancels a context when one directory is barriered.
type cancelAtBarrier struct {
	faultfixture.BaseFaultInjector

	directory string
	cancel    context.CancelFunc
}

func (c *cancelAtBarrier) OnDirBarrier(path string) error {
	if path == c.directory {
		c.cancel()
	}
	return nil
}

// A closure answer never accompanies an error: a context cancelled while the
// closure is being proven yields no "closed".
func TestRemoteTaskClosedGivesNoAnswerWithACancellation(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, seed, original := lifecyclefixture.NewAppTestTask(t, false)
	_, meta, err := seed.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	req := *original
	req.TaskID = strings.Repeat("d", 32)
	req.Remote = &taskremote.RemoteBinding{StorageLayout: taskremote.RemoteDataOrganized, OriginRootID: strings.Repeat("b", 32), IntentSHA256: strings.Repeat("c", 64)}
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
	taskfixture.Complete(t, td)
	reader := taskfixture.Reader(t, store)
	if closed, closedErr := reader.ProveRemoteTaskClosed(ctx, req.TaskID); closedErr != nil || !closed {
		t.Fatalf("closed task = %v, %v; want closed", closed, closedErr)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	reader.SetFaultInjector(&cancelAtBarrier{directory: filepath.Join(td.Dir, "lifetime"), cancel: cancel})
	t.Cleanup(func() { reader.SetFaultInjector(nil) })
	if closed, closedErr := reader.ProveRemoteTaskClosed(ctx, req.TaskID); !errors.Is(closedErr, context.Canceled) || closed {
		t.Fatalf("closure cancelled at its proof = %v, %v; want no answer with the cancellation", closed, closedErr)
	}
}

// A resumed retirement that finds a completion record accepts it only when it
// is exactly this tombstone's record. A different completion fails closed:
// the retirement is not reported applied and no bytes are deleted.
func TestRetirementRefusesAMismatchedCompletionAndDeletesNothing(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, id := transferfixture.SentOrigin(t)
	_, snapshot, err := remotesnapshot.LoadSnapshot(ctx, store, id)
	if err != nil {
		t.Fatal(err)
	}
	frozen := filepath.Join(snapshot.Name(), "input")
	if err = snapshot.Close(); err != nil {
		t.Fatal(err)
	}
	journal, err := store.OpenRemoteReferenceContext(ctx, id, false)
	if err != nil {
		t.Fatal(err)
	}
	var layout taskremote.RemoteOriginLayout
	if err = journal.ReadWithLock(ctx, taskdir.ObserveControlReads, func(tx *taskdir.ControlTransaction) error {
		return tx.Read("origin-layout.json", &layout)
	}); err != nil {
		t.Fatal(err)
	}
	tombstone := remotetombstone.RetirementRecord{Version: 1, RootID: store.RootID, TaskID: id, Role: remotedata.Origin, StorageLayout: layout.StorageLayout, Families: remotedata.Families(remotedata.Origin), CreatedAt: "2026-01-01T00:00:00Z"}
	other := tombstone
	other.CreatedAt = "2026-01-02T00:00:00Z"
	_, err = journal.PutContext(ctx, "retirement.json", tombstone)
	if err == nil {
		_, err = journal.PutContext(ctx, "retirement-complete.json", other)
	}
	if err = errors.Join(err, journal.Close()); err != nil {
		t.Fatal(err)
	}
	report, err := Retire(ctx, store, id, remotedata.Origin, true)
	if !errors.Is(err, task.ErrEvidenceFault) || report.Applied {
		t.Fatalf("retirement over a mismatched completion = %+v, %v; want an evidence fault and nothing applied", report, err)
	}
	if data, readErr := os.ReadFile(frozen); readErr != nil || string(data) != "frozen bytes" {
		t.Fatalf("bytes deleted over a mismatched completion: %q, %v", data, readErr)
	}
}

// Finishing a retirement deletes bytes on the existing tombstone, so the
// tombstone is returned only once its read is proven: with the proof failing
// the session returns uncertainty and no record, and a retry returns it.
func TestRetirementReturnsAnExistingTombstoneOnlyWithItsProof(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, id := transferfixture.SentOrigin(t)
	if report, err := Retire(ctx, store, id, remotedata.Origin, true); err != nil || !report.Applied {
		t.Fatalf("retire = %+v, %v", report, err)
	}
	reader := taskfixture.Reader(t, store)
	published, retired, err := remotetombstone.ReadRetirement(ctx, reader, id, remotedata.Origin)
	if err != nil || !retired {
		t.Fatalf("published tombstone = %+v, %v, %v", published, retired, err)
	}
	journal, err := remotetombstone.OpenJournal(ctx, store, id, remotedata.Origin, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := journal.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	session := retirementSession{store: store, reader: reader, journal: journal, id: id, role: remotedata.Origin, layout: published.StorageLayout}
	fault := prooffixture.ArmReference(t, store, id)
	var report RetirementReport
	record, err := session.tombstone(ctx, &report)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || !reflect.DeepEqual(record, remotetombstone.RetirementRecord{}) || fault.Refused() == 0 {
		t.Fatalf("tombstone over an unproven read = %+v, %v after %d refused proofs; want uncertain durability and no record", record, err, fault.Refused())
	}
	fault.Disarm()
	if record, err = session.tombstone(ctx, &report); err != nil || !reflect.DeepEqual(record, published) {
		t.Fatalf("tombstone over a proven read = %+v, %v; want the published tombstone", record, err)
	}
}
