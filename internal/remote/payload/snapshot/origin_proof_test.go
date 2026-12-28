package snapshot_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/transferfixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/retirement"
	remotesnapshot "github.com/hishamkaram/delegation-layer/internal/remote/payload/snapshot"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	filemanifest "github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// The frozen snapshot is uploaded and run in on its manifest and frozen
// records. Loading it and resuming its preparation each prove them: with the
// proof failing neither returns a manifest or an open snapshot.
func TestSnapshotProvesItsFrozenManifestBeforeReturningBytes(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, id := transferfixture.SentOrigin(t)
	fault := prooffixture.ArmReference(t, store, id)
	manifest, snapshot, err := remotesnapshot.LoadSnapshot(ctx, store, id)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || snapshot != nil || !reflect.DeepEqual(manifest, filemanifest.Manifest{}) || fault.Refused() == 0 {
		t.Fatalf("load over an unproven frozen manifest = %+v, %v, %v after %d refused proofs; want uncertain durability and nothing returned", manifest, snapshot, err, fault.Refused())
	}
	fault.ResetRefusals()
	manifest, snapshot, err = remotesnapshot.PrepareSnapshot(ctx, store, id, t.TempDir(), []string{"input"})
	if !errors.Is(err, prooferr.ErrUncertainDurability) || snapshot != nil || !reflect.DeepEqual(manifest, filemanifest.Manifest{}) || fault.Refused() == 0 {
		t.Fatalf("resumed preparation over an unproven frozen manifest = %+v, %v, %v after %d refused proofs; want uncertain durability and nothing returned", manifest, snapshot, err, fault.Refused())
	}
	fault.Disarm()
	manifest, snapshot, err = remotesnapshot.LoadSnapshot(ctx, store, id)
	if err != nil || len(manifest.Entries) != 1 {
		t.Fatalf("load over a proven frozen manifest = %+v, %v; want its one entry", manifest, err)
	}
	if err = snapshot.Close(); err != nil {
		t.Fatal(err)
	}
}

// A use of a retired snapshot is refused on the tombstone. With the tombstone
// unproven the refusal is not given; the proof's failure is reported instead.
func TestRetiredSnapshotRefusalProvesTheTombstone(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, id := transferfixture.SentOrigin(t)
	if report, err := retirement.Retire(ctx, store, id, remotedata.Origin, true); err != nil || !report.Applied {
		t.Fatalf("retire = %+v, %v", report, err)
	}
	fault := prooffixture.ArmReference(t, store, id)
	_, snapshot, err := remotesnapshot.LoadSnapshot(ctx, store, id)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, taskdir.ErrRemoteDataRetired) || snapshot != nil || fault.Refused() == 0 {
		t.Fatalf("load over an unproven tombstone = %v after %d refused proofs; want uncertain durability and no refusal", err, fault.Refused())
	}
	fault.Disarm()
	if _, _, err = remotesnapshot.LoadSnapshot(ctx, store, id); !errors.Is(err, taskdir.ErrRemoteDataRetired) {
		t.Fatalf("load over a proven tombstone = %v, want retired", err)
	}
}

// A resumed preparation freezes bytes outside the journal on the manifest it
// read from it. With the manifest unproven nothing is frozen: a file missing
// from the snapshot stays missing. A retry over a proven manifest freezes it.
func TestResumedSnapshotProvesItsManifestBeforeFreezingBytes(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, id := transferfixture.SentOrigin(t)
	_, snapshot, err := remotesnapshot.LoadSnapshot(ctx, store, id)
	if err != nil {
		t.Fatal(err)
	}
	frozen := filepath.Join(snapshot.Name(), "input")
	if err = errors.Join(snapshot.Close(), os.Remove(frozen), os.Remove(filepath.Join(store.Root, "remote-refs", id, "frozen.json"))); err != nil {
		t.Fatal(err)
	}
	source := t.TempDir()
	if err = os.WriteFile(filepath.Join(source, "input"), []byte("frozen bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	fault := prooffixture.ArmReference(t, store, id)
	manifest, snapshot, err := remotesnapshot.PrepareSnapshot(ctx, store, id, source, []string{"input"})
	if !errors.Is(err, prooferr.ErrUncertainDurability) || snapshot != nil || !reflect.DeepEqual(manifest, filemanifest.Manifest{}) || fault.Refused() == 0 {
		t.Fatalf("resumed freeze over an unproven manifest = %+v, %v, %v after %d refused proofs; want uncertain durability and nothing returned", manifest, snapshot, err, fault.Refused())
	}
	if _, statErr := os.Lstat(frozen); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("bytes frozen over an unproven manifest: %v", statErr)
	}
	fault.Disarm()
	if _, snapshot, err = remotesnapshot.PrepareSnapshot(ctx, store, id, source, []string{"input"}); err != nil {
		t.Fatalf("resumed freeze over a proven manifest: %v", err)
	}
	data, err := os.ReadFile(frozen)
	if err = errors.Join(err, snapshot.Close()); err != nil || string(data) != "frozen bytes" {
		t.Fatalf("frozen bytes = %q, %v", data, err)
	}
}
