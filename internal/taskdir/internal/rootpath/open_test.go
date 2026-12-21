package rootpath_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func TestStoreInitAndOpen(t *testing.T) {
	tmpDir := t.TempDir()
	storeRoot := filepath.Join(tmpDir, "state-store")

	// 1. Init
	s, initErr := taskdir.InitStore(storeRoot)
	if initErr != nil {
		t.Fatalf("InitStore failed: %v", initErr)
	}
	defer storefixture.Close(t, s)

	if s.RootID == "" {
		t.Fatalf("expected non-empty RootID")
	}

	// 2. Probe filesystem
	if probeErr := s.ProbeFilesystemSupport(); probeErr != nil {
		t.Fatalf("ProbeFilesystemSupport failed: %v", probeErr)
	}

	// 3. Re-open
	s2, openErr := taskdir.OpenStore(storeRoot)
	if openErr != nil {
		t.Fatalf("OpenStore failed: %v", openErr)
	}
	defer storefixture.Close(t, s2)

	if s2.RootID != s.RootID {
		t.Errorf("expected RootID %s, got %s", s.RootID, s2.RootID)
	}
}

func TestCanceledStoreOpenDoesNotInitializeOrProbe(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing-store")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	store, err := taskdir.OpenStoreWithPredicatesContext(ctx, missing, predicate.Default())
	if store != nil {
		t.Cleanup(func() {
			if closeErr := store.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		})
	}
	if store != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled open returned store=%v error=%v", store, err)
	}
	if _, err := os.Lstat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled open created a store: %v", err)
	}
}

func TestCanceledExistingStoreOpenStopsBeforeMetadataRead(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	opened, err := taskdir.OpenStoreWithPredicatesContext(ctx, store.Root, predicate.Default())
	if opened != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled existing open returned store=%v error=%v", opened, err)
	}
}

func TestExistingStoreMetadataDoesNotProbeOrCreateFiles(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	probe := filepath.Join(store.Root, ".probe")
	testassert.Must(t, os.Remove(probe))
	testassert.Must(t, os.WriteFile(probe, []byte("probe must not run"), 0o600))
	before, err := os.ReadDir(store.Root)
	testassert.Must(t, err)
	opened, err := taskdir.OpenExistingStoreMetadataContext(t.Context(), store.Root, predicate.Default())
	testassert.Must(t, err)
	if opened.RootID != store.RootID {
		t.Fatal("metadata open changed root identity")
	}
	testassert.Must(t, opened.Close())
	after, err := os.ReadDir(store.Root)
	testassert.Must(t, err)
	if len(before) != len(after) {
		t.Fatal("metadata open created root entries")
	}
	for index, entry := range before {
		if entry.Name() != after[index].Name() {
			t.Fatal("metadata open changed root inventory")
		}
	}
	data, err := os.ReadFile(probe)
	testassert.Must(t, err)
	if string(data) != "probe must not run" {
		t.Fatal("metadata open changed the forbidden probe sentinel")
	}
}

func TestExistingStoreMetadataRefusesMissingMaintenanceLockWithoutCreation(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	path := filepath.Join(store.Root, ".maintenance.lock")
	testassert.Must(t, os.Remove(path))
	opened, err := taskdir.OpenExistingStoreMetadataContext(t.Context(), store.Root, predicate.Default())
	if opened != nil || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing maintenance inode was repaired: store=%v err=%v", opened, err)
	}
	if _, err = os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("metadata open created missing lock: %v", err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = taskdir.OpenExistingStoreMetadataContext(canceled, store.Root, predicate.Default()); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled metadata open: %v", err)
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if _, err = taskdir.OpenExistingStoreMetadataContext(t.Context(), missing, predicate.Default()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing root was initialized: %v", err)
	}
	if _, err = os.Lstat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing root was created: %v", err)
	}
}
