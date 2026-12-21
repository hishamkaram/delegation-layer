package taskdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"golang.org/x/sys/unix"
)

func TestStoreProbeDeadlineLeavesNoProbeAndAllowsRetry(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	if err := store.maintLock.LockEXNonblocking(); err != nil {
		t.Fatal(err)
	}
	locked := true
	defer func() {
		if locked {
			if err := store.maintLock.Unlock(); err != nil {
				t.Error(err)
			}
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	opened, err := OpenStoreWithPredicatesContext(ctx, store.Root, predicate.Default())
	if opened != nil {
		unexpected := opened
		t.Cleanup(func() {
			if closeErr := unexpected.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		})
	}
	if opened != nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired store open returned store=%v error=%v", opened, err)
	}
	entries, err := os.ReadDir(filepath.Join(store.Root, ".probe"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("expired probe left artifacts: entries=%v error=%v", entries, err)
	}
	if unlockErr := store.maintLock.Unlock(); unlockErr != nil {
		t.Fatal(unlockErr)
	}
	locked = false
	opened, err = OpenStoreWithPredicatesContext(context.Background(), store.Root, predicate.Default())
	if err != nil {
		t.Fatalf("fresh open after deadline failed: %v", err)
	}
	if closeErr := opened.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
}

// The probe keeps its scratch non-durable, so it must still refuse an unsafe
// scratch parent instead of writing through it.
func TestProbeRefusesSymlinkedScratchParent(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	probeParent := filepath.Join(store.Root, ".probe")
	if err := os.RemoveAll(probeParent); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, probeParent); err != nil {
		t.Fatal(err)
	}
	if err := store.ProbeFilesystemSupport(); err == nil {
		t.Fatal("probe accepted a symlinked .probe parent")
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatalf("probe wrote through the symlink: entries=%v error=%v", entries, err)
	}
}

// Each probe owns only its exclusive scratch directory; a concurrent probe's
// scratch survives another probe's cleanup.
func TestProbeRemovesOnlyItsOwnScratch(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	foreign := filepath.Join(store.Root, ".probe", "concurrent-probe")
	if err := os.MkdirAll(foreign, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := store.ProbeFilesystemSupport(); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(store.Root, ".probe"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "concurrent-probe" {
		t.Fatalf("probe scratch after cleanup = %v, want only the concurrent probe's", entries)
	}
}

func TestUnpublishedStoreConsumesFailedMaintenanceUnlock(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	opening, err := openStoreMetadataContext(t.Context(), store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	fault := &proofUnlockFailure{lockFault: lockFault{path: maintenanceLockName}}
	opening.SetFaultInjector(fault)
	got, err := opening.finish(opening.ProbeFilesystemSupportContext(t.Context()))
	if got != nil || !errors.Is(err, unix.EIO) || fault.unlocks == 0 {
		t.Fatalf("construction did not retain unlock failure: %v, %v", got, err)
	}
	if err = store.maintLock.LockEXNonblocking(); err != nil {
		t.Fatalf("unpublished owner retained maintenance: %v", err)
	}
	if err = store.maintLock.Unlock(); err != nil {
		t.Fatal(err)
	}
	if err = store.ProbeFilesystemSupportContext(t.Context()); err != nil {
		t.Fatal(err)
	}
}
