package taskdir

import (
	"os"
	"path/filepath"
	"testing"
)

// The probe keeps its scratch non-durable, so it must still refuse an unsafe
// scratch parent instead of writing through it.
func TestProbeRefusesSymlinkedScratchParent(t *testing.T) {
	store := testStore(t)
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
	store := testStore(t)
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
