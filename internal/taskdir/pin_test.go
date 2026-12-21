package taskdir

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"

	"golang.org/x/sys/unix"
)

func TestRootPinIsPassiveAndAgreesAcrossOwners(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	reader := storefixture.ReadOnly(t, store.Root, OpenReadOnlyStoreContext)
	before := rootPinEntryNames(t, store.Root)
	pin, err := store.PinRootContext(t.Context())
	testassert.Must(t, err)
	readonly, err := reader.PinRootContext(t.Context())
	testassert.Must(t, err)
	if !pin.Equal(readonly) || pin.Root() != store.Root || pin.RootID() != store.RootID {
		t.Fatalf("store and reader identity disagree: %#v %#v", pin, readonly)
	}
	// Compare against a separate actual filesystem observation, not a recreated
	// pathname-derived expected pin.
	directory, err := os.Open(store.Root)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, directory.Close()) }()
	info, err := directory.Stat()
	testassert.Must(t, err)
	visible, err := os.Lstat(pin.Root())
	testassert.Must(t, err)
	if !os.SameFile(info, visible) {
		t.Fatal("pin root path differs from actual directory")
	}
	var native unix.Stat_t
	testassert.Must(t, unix.Fstat(int(directory.Fd()), &native))
	if pin.Inode() != uint64(native.Ino) || pin.Device() != uint64(native.Dev) {
		t.Fatal("pin did not record the actual native directory identity")
	}
	if after := rootPinEntryNames(t, store.Root); !slices.Equal(before, after) {
		t.Fatalf("observation changed entries: %v -> %v", before, after)
	}
}

func TestRootPinRejectsCancellationAndClosedOwners(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	reader := storefixture.ReadOnly(t, store.Root, OpenReadOnlyStoreContext)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := store.PinRootContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("store cancellation: %v", err)
	}
	if _, err := reader.PinRootContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("reader cancellation: %v", err)
	}
	testassert.Must(t, reader.Close())
	if _, err := reader.PinRootContext(t.Context()); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed reader: %v", err)
	}
	testassert.Must(t, store.Close())
	if _, err := store.PinRootContext(t.Context()); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed store: %v", err)
	}
}

func TestRootPinRejectsReplacementWithIdenticalMetadata(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	reader := storefixture.ReadOnly(t, store.Root, OpenReadOnlyStoreContext)
	original, err := store.PinRootContext(t.Context())
	testassert.Must(t, err)
	metadata, err := os.ReadFile(filepath.Join(store.Root, "root.json"))
	testassert.Must(t, err)
	retained := store.Root + "-retained"
	testassert.Must(t, os.Rename(store.Root, retained))
	// Both roots stay inside testStore's temporary parent, whose cleanup follows
	// closure of all stores and readers, including the original pinned handles.
	testassert.Must(t, os.Mkdir(store.Root, 0o700))
	testassert.Must(t, os.WriteFile(filepath.Join(store.Root, "root.json"), metadata, 0o600))
	if _, err = store.PinRootContext(t.Context()); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("original store accepted replaced root: %v", err)
	}
	if _, err = reader.PinRootContext(t.Context()); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("original reader accepted replaced root: %v", err)
	}
	clone, err := OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, clone.Close()) })
	cloned, err := clone.PinRootContext(t.Context())
	testassert.Must(t, err)
	if cloned.Root() != original.Root() || cloned.RootID() != original.RootID() {
		t.Fatal("fixture did not preserve metadata identity")
	}
	if cloned.Equal(original) {
		t.Fatal("native directory replacement compared equal")
	}
	if cloned.Device() == original.Device() && cloned.Inode() == original.Inode() {
		t.Fatal("fixture did not replace native directory")
	}
}

func TestRootPinRejectsMissingAliasedAndUnprotectedPath(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	retained := store.Root + "-retained"
	testassert.Must(t, os.Rename(store.Root, retained))
	if _, err := store.PinRootContext(t.Context()); !errors.Is(err, taskfault.ErrIdentityMismatch) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing path causes lost: %v", err)
	}
	testassert.Must(t, os.Symlink(retained, store.Root))
	if _, err := store.PinRootContext(t.Context()); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("alias accepted: %v", err)
	}
	testassert.Must(t, os.Remove(store.Root))
	testassert.Must(t, os.Rename(retained, store.Root))
	testassert.Must(t, os.Chmod(store.Root, 0o755))
	if _, err := store.PinRootContext(t.Context()); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("unprotected root accepted: %v", err)
	}
}

func rootPinEntryNames(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir(root)
	testassert.Must(t, err)
	names := make([]string, len(entries))
	for index, entry := range entries {
		names[index] = entry.Name()
	}
	return names
}

// denyRootLookup makes the store root's pathname unsearchable, so a native
// observation of it fails while the store's own rooted handle keeps working.
func denyRootLookup(t *testing.T, s *Store) {
	t.Helper()
	parent := filepath.Dir(s.Root)
	testassert.Must(t, os.Chmod(parent, 0))
	t.Cleanup(func() { testassert.Must(t, os.Chmod(parent, 0o700)) })
}

// A native failure to observe the root's pathname decided nothing about its
// identity: it keeps its native cause and carries no identity label.
func TestRootPinNativeFailureIsNotAnIdentityVerdict(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	denyRootLookup(t, s)
	_, err := s.PinRootContext(t.Context())
	if !errors.Is(err, fs.ErrPermission) || errors.Is(err, taskfault.ErrIdentityMismatch) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("root pin with an unsearchable pathname = %v; want its native cause without an identity or evidence label", err)
	}
}

// Beside a failed proof, IndependentNative keeps a root pin's native fault
// with its cause and withholds the pin's identity verdicts, whether the
// pathname names another directory or nothing at all.
func TestRootPinFaultsBesideAFailedProof(t *testing.T) {
	for _, tc := range []struct {
		name    string
		arrange func(t *testing.T, s *Store)
		native  bool
	}{
		{name: "native", arrange: denyRootLookup, native: true},
		{name: "replaced root", arrange: func(t *testing.T, s *Store) {
			moveRootAside(t, s)
			testassert.Must(t, os.Mkdir(s.Root, 0o700))
			t.Cleanup(func() { testassert.Must(t, os.Remove(s.Root)) })
		}},
		{name: "missing root", arrange: moveRootAside},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, d := controlfixture.Open(t, InitStore)
			_, err := d.Put("read.json", controlfixture.Record{Request: "read"})
			testassert.Must(t, err)
			tc.arrange(t, s)
			s.SetFaultInjector(&prooffixture.VerificationFault{FailAt: "directory", Failure: errors.New("injected barrier failure")})
			t.Cleanup(func() { s.SetFaultInjector(nil) })
			err = d.WithLock(t.Context(), func(tx *ControlTransaction) error {
				var saved controlfixture.Record
				if readErr := tx.Read("read.json", &saved); readErr != nil {
					return readErr
				}
				_, pinErr := s.PinRootContext(t.Context())
				if pinErr == nil {
					t.Fatal("root pin succeeded over an arranged fault")
				}
				return tx.IndependentNative(pinErr)
			})
			if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, fs.ErrPermission) != tc.native {
				t.Fatalf("root pin fault beside a failed proof = %v; want uncertain durability, native cause kept=%v", err, tc.native)
			}
			prooffixture.RequireNoClass(t, tc.name, err)
		})
	}
}

// moveRootAside renames the store root's pathname away, leaving the store's
// rooted handle on the original directory, and restores it after the test.
func moveRootAside(t *testing.T, s *Store) {
	t.Helper()
	aside := s.Root + ".aside"
	testassert.Must(t, os.Rename(s.Root, aside))
	t.Cleanup(func() { testassert.Must(t, os.Rename(aside, s.Root)) })
}
