package snapshot

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote/payload/bytejournal"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	filemanifest "github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// A snapshot whose source file is missing fails building its manifest from
// the caller's files, outside the journal; that fault is kept beside a
// failed proof of the layout read.
func TestSnapshotSourceFaultSurvivesAFailedLayoutProof(t *testing.T) {
	ctx := transferbudget.Context(t)
	store := supervisorfixtureinspection.NewInspectionStore(t)
	id := strings.Repeat("d", 32)
	source := t.TempDir()
	prepare := func() error {
		_, snapshot, err := PrepareSnapshot(ctx, store, id, source, []string{"missing"})
		if snapshot != nil {
			err = errors.Join(err, snapshot.Close())
		}
		return err
	}
	// The first attempt records the layout the later ones read.
	if err := prepare(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("snapshot of a missing source file = %v; want the missing file", err)
	}
	prooffixture.AssertExternalFault(t, store, id, func(err error) bool { return errors.Is(err, os.ErrNotExist) }, prepare)
}

// Cancel the source read only after the transaction has selected a layout.
// Cancelling the outer operation earlier could bypass the manifest entirely.
func TestSnapshotCancellationSurvivesAFailedLayoutProof(t *testing.T) {
	ctx := transferbudget.Context(t)
	store := supervisorfixtureinspection.NewInspectionStore(t)
	id := strings.Repeat("d", 32)
	journal, err := store.OpenRemoteReferenceContext(ctx, id, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := journal.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = journal.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		_, layoutErr := bytejournal.SnapshotLayout(tx, true)
		return layoutErr
	}); err != nil {
		t.Fatal(err)
	}
	source, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := source.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = source.WriteFile("input", []byte("source"), 0o600); err != nil {
		t.Fatal(err)
	}
	attempt := func() error {
		return journal.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
			if _, layoutErr := bytejournal.SnapshotLayout(tx, false); layoutErr != nil {
				return layoutErr
			}
			canceled, cancel := context.WithCancel(ctx)
			cancel()
			_, buildErr := snapshotManifest(canceled, tx, source, []string{"input"})
			return buildErr
		})
	}
	prooffixture.AssertExternalFault(t, store, id, func(err error) bool { return errors.Is(err, context.Canceled) }, attempt)
}

// A valid selector can still name an oversized file. Its structural refusal
// must wait for proof of the recorded layout, unlike a native source fault.
func TestSnapshotSizeRefusalRequiresLayoutProof(t *testing.T) {
	ctx := transferbudget.Context(t)
	store := supervisorfixtureinspection.NewInspectionStore(t)
	id := strings.Repeat("d", 32)
	source := t.TempDir()
	path := filepath.Join(source, "input")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, filemanifest.MaxFileBytes+1); err != nil {
		t.Fatal(err)
	}
	prepare := func() error {
		manifest, snapshot, err := PrepareSnapshot(ctx, store, id, source, []string{"input"})
		if snapshot != nil || len(manifest.Entries) != 0 {
			t.Fatalf("unexpected snapshot or manifest on refused input: %v", errors.Join(err, closeRoot(snapshot)))
		}
		return err
	}
	assertOversized := func() {
		t.Helper()
		if err := prepare(); err == nil || errors.Is(err, prooferr.ErrUncertainDurability) || !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("oversized input with proven layout = %v; want size refusal", err)
		}
	}
	assertOversized() // Persist the layout without publishing a manifest.
	fault := prooffixture.NewBarrier(filepath.Join(store.Root, "remote-refs", id), true)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	store.SetFaultInjector(fault)
	if err := prepare(); !errors.Is(err, prooferr.ErrUncertainDurability) || strings.Contains(err.Error(), "exceeds") || fault.Refused() != 1 {
		t.Fatalf("oversized input over %d failed proofs = %v; want uncertainty alone", fault.Refused(), err)
	}
	fault.Disarm()
	assertOversized()
	assertCorrectedSnapshot(t, store, id, source)
}

func assertCorrectedSnapshot(t *testing.T, store *taskdir.Store, id, source string) {
	t.Helper()
	ctx := transferbudget.Context(t)
	if err := os.WriteFile(filepath.Join(source, "input"), []byte("corrected"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest, snapshot, err := PrepareSnapshot(ctx, store, id, source, []string{"input"})
	if err != nil {
		t.Fatal(err)
	}
	data, err := snapshot.ReadFile("input")
	if err = errors.Join(err, snapshot.Close()); err != nil || string(data) != "corrected" || len(manifest.Entries) != 1 || manifest.Entries[0].SHA256 != taskdigest.ComputeSHA256(data) {
		t.Fatalf("retry after correction = %q, %+v, %v", data, manifest, err)
	}
}

// Opening frozen snapshot bytes is a native effect on the manifest records
// the transaction proves as it returns; its fault is kept beside that proof's
// failure, whether the snapshot directory or its workspace fails to open.
func TestSnapshotOpenFaultSurvivesAFailedManifestProof(t *testing.T) {
	for _, broken := range []struct {
		name     string
		damage   func(t *testing.T, snapshot string)
		external func(error) bool
	}{
		{"snapshot directory", func(t *testing.T, snapshot string) {
			if err := os.Chmod(snapshot, 0o750); err != nil {
				t.Fatal(err)
			}
		}, prooffixture.NotPrivate},
		{"workspace", func(t *testing.T, snapshot string) {
			workspace := filepath.Join(snapshot, "workspace")
			if err := os.Rename(workspace, workspace+".moved"); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(workspace, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}, prooffixture.NativeFault("not a directory")},
	} {
		t.Run(broken.name, func(t *testing.T) {
			store, id := frozenSnapshot(t)
			snapshot, err := remotedata.Path(taskremote.RemoteDataOrganized, store.Root, store.RootID, id, remotedata.Snapshot)
			if err != nil {
				t.Fatal(err)
			}
			broken.damage(t, snapshot)
			prooffixture.AssertExternalFault(t, store, id, broken.external, func() error {
				_, loaded, loadErr := LoadSnapshot(transferbudget.Context(t), store, id)
				return errors.Join(loadErr, closeRoot(loaded))
			})
		})
	}
}

// frozenSnapshot prepares one snapshot of a single input file.
func frozenSnapshot(t *testing.T) (*taskdir.Store, string) {
	t.Helper()
	ctx := transferbudget.Context(t)
	store := supervisorfixtureinspection.NewInspectionStore(t)
	id := strings.Repeat("d", 32)
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "input"), []byte("frozen"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, snapshot, err := PrepareSnapshot(ctx, store, id, source, []string{"input"})
	if err = errors.Join(err, closeRoot(snapshot)); err != nil {
		t.Fatal(err)
	}
	return store, id
}

func closeRoot(root *os.Root) error {
	if root == nil {
		return nil
	}
	return root.Close()
}
