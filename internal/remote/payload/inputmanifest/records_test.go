package inputmanifest_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote/payload/inputmanifest"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	filemanifest "github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	supervisorfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestMissingEntryRequiresProofOfReadyManifest(t *testing.T) {
	ctx := transferbudget.Context(t)
	store := supervisorfixture.NewInspectionStore(t)
	id := strings.Repeat("c", 32)
	journal, err := store.OpenRemoteInputJournalContext(ctx, id, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := journal.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	run := func(fn func(*taskdir.ControlTransaction) error) error { return journal.WithLock(ctx, fn) }
	read := func() error {
		return run(func(tx *taskdir.ControlTransaction) error {
			got, readErr := inputmanifest.Read(tx)
			if readErr != nil && got.Entries != nil {
				t.Errorf("failed read returned a partial manifest: %+v", got)
			}
			return readErr
		})
	}
	dir := filepath.Join(store.Root, "remote-inputs", id)
	empty := prooffixture.NewBarrier(dir, true)
	store.SetFaultInjector(empty)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	if err = read(); !task.RecordAbsent(err) || empty.Barriers() != 0 {
		t.Fatalf("missing primary: %v after %d barriers", err, empty.Barriers())
	}
	store.SetFaultInjector(nil)
	manifest := filemanifest.Manifest{Entries: []filemanifest.Entry{
		{Path: "first", SHA256: strings.Repeat("a", 64)},
		{Path: "second", SHA256: strings.Repeat("b", 64)},
	}}
	write := func(tx *taskdir.ControlTransaction) error { return inputmanifest.Write(tx, &manifest) }
	if err = run(write); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(dir, "input-00001.json")); err != nil {
		t.Fatal(err)
	}
	requireMissingDependency(t, store, dir, read)
	if err = run(write); err != nil {
		t.Fatal(err)
	}
	got, err := taskdir.ControlValue(run, inputmanifest.Read)
	if err != nil || !slices.Equal(got.Entries, manifest.Entries) {
		t.Fatalf("replayed manifest = %+v, %v", got, err)
	}
}

func requireMissingDependency(t *testing.T, store *taskdir.Store, dir string, read func() error) {
	t.Helper()
	fault := prooffixture.NewBarrier(dir, true)
	store.SetFaultInjector(fault)
	if err := read(); fault.Refused() != 1 || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, os.ErrNotExist) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("unproven dependency: %v after %d refusals", err, fault.Refused())
	}
	fault.Disarm()
	if err := read(); !errors.Is(err, task.ErrEvidenceFault) || !errors.Is(err, os.ErrNotExist) || task.RecordAbsent(err) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("proven manifest with missing entry: %v", err)
	}
}
