package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Borrowed validation reuses the open admission store only while the root
// pathname still binds the same validated root metadata.
func TestBorrowedSubmissionValidationAcceptsUnchangedRootAndKeepsStoreOpen(t *testing.T) {
	store, td, req := newAppTestTask(t, false)
	defer closeAppTestTask(t, store, td)
	meta := &task.MetaRecord{RunnerExecutable: "/tmp/recorded-runner"}
	observe := submissionValidationRootContext(Dependencies{ResourceChecker: fixtureResources})
	if err := admission.ValidateBorrowedSubmissionRunnerContext(t.Context(), store, observe, td, req, meta, meta.RunnerExecutable, meta.RunnerExecutable); err != nil {
		t.Fatalf("unchanged root rejected: %v", err)
	}
	if err := admission.ValidateBorrowedSubmissionRunnerContext(t.Context(), store, observe, td, req, meta, "/tmp/other-runner", "/tmp/other-runner"); !errors.Is(err, task.ErrIdentityMismatch) {
		t.Fatalf("different worker crossed recorded binding: %v", err)
	}
	if _, err := store.PinRootContext(t.Context()); err != nil {
		t.Fatalf("borrowed store was closed by validation: %v", err)
	}
}

func TestBorrowedSubmissionValidationRefusesChangedRootIdentity(t *testing.T) {
	err := validateWithReplacedRootRecord(t, func(data []byte, rootID string) []byte {
		return []byte(strings.Replace(string(data), rootID, strings.Repeat("e", 32), 1))
	})
	if !errors.Is(err, task.ErrIdentityMismatch) {
		t.Fatalf("changed root identity was not refused as a mismatch: %v", err)
	}
}

func TestBorrowedSubmissionValidationRefusesMalformedRootRecord(t *testing.T) {
	err := validateWithReplacedRootRecord(t, func([]byte, string) []byte { return []byte("{not json") })
	if err == nil || !strings.Contains(err.Error(), "root.json") {
		t.Fatalf("malformed root metadata was not refused by its re-read: %v", err)
	}
}

// validateWithReplacedRootRecord replaces root.json under a borrowed store and
// runs the borrowed validation once.
func validateWithReplacedRootRecord(t *testing.T, replace func(data []byte, rootID string) []byte) error {
	t.Helper()
	store, td, req := newAppTestTask(t, false)
	defer closeAppTestTask(t, store, td)
	rootRecord := filepath.Join(store.Root, "root.json")
	data, err := os.ReadFile(rootRecord)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(rootRecord); err != nil {
		t.Fatal(err)
	}
	writeAppTestFile(t, rootRecord, replace(data, store.RootID))
	meta := &task.MetaRecord{RunnerExecutable: "/tmp/recorded-runner"}
	observe := submissionValidationRootContext(Dependencies{ResourceChecker: fixtureResources})
	return admission.ValidateBorrowedSubmissionRunnerContext(t.Context(), store, observe, td, req, meta, meta.RunnerExecutable, meta.RunnerExecutable)
}

func TestBorrowedSubmissionValidationRefusesReplacedRoot(t *testing.T) {
	store, td, req := newAppTestTask(t, false)
	defer closeAppTestTask(t, store, td)
	moved := store.Root + ".moved"
	if err := os.Rename(store.Root, moved); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(store.Root); err != nil {
			t.Error(err)
		}
		if err := os.Rename(moved, store.Root); err != nil {
			t.Error(err)
		}
	})
	if err := os.CopyFS(store.Root, os.DirFS(moved)); err != nil {
		t.Fatal(err)
	}
	meta := &task.MetaRecord{RunnerExecutable: "/tmp/recorded-runner"}
	observe := submissionValidationRootContext(Dependencies{ResourceChecker: fixtureResources})
	// The borrowed store's own pin refuses the new directory identity before any re-read.
	err := admission.ValidateBorrowedSubmissionRunnerContext(t.Context(), store, observe, td, req, meta, meta.RunnerExecutable, meta.RunnerExecutable)
	if !errors.Is(err, task.ErrIdentityMismatch) {
		t.Fatalf("replaced root was not refused as a mismatch: %v", err)
	}
}

// A valid borrowed pin is still refused when the fresh observation names a
// different root: the comparison, not the borrowed pin, decides.
func TestBorrowedSubmissionValidationRefusesADifferentObservedRoot(t *testing.T) {
	store, td, req := newAppTestTask(t, false)
	defer closeAppTestTask(t, store, td)
	other, otherTask, _ := newAppTestTask(t, false)
	defer closeAppTestTask(t, other, otherTask)
	observed := 0
	observe := func(ctx context.Context, _ string) (taskdir.RootPin, error) {
		observed++
		return other.PinRootContext(ctx)
	}
	meta := &task.MetaRecord{RunnerExecutable: "/tmp/recorded-runner"}
	err := admission.ValidateBorrowedSubmissionRunnerContext(t.Context(), store, observe, td, req, meta, meta.RunnerExecutable, meta.RunnerExecutable)
	if observed != 1 || !errors.Is(err, task.ErrIdentityMismatch) {
		t.Fatalf("different observed root was not refused by the comparison: observed=%d err=%v", observed, err)
	}
}

// A full store reopen refuses a root whose maintenance lock is gone or unsafe,
// with a typed evidence fact; borrowed validation must refuse the same, and
// also a lock replaced since the store opened, before any permit.
func TestBorrowedSubmissionValidationRefusesLostMaintenanceLock(t *testing.T) {
	cases := map[string]error{"missing": os.ErrNotExist, "unsafe-mode": task.ErrEvidenceFault, "replaced": task.ErrIdentityMismatch}
	for change, want := range cases {
		t.Run(change, func(t *testing.T) {
			store, td, req := newAppTestTask(t, false)
			defer closeAppTestTask(t, store, td)
			changeMaintenanceLock(t, filepath.Join(store.Root, ".maintenance.lock"), change)
			meta := &task.MetaRecord{RunnerExecutable: "/tmp/recorded-runner"}
			observe := submissionValidationRootContext(Dependencies{ResourceChecker: fixtureResources})
			err := admission.ValidateBorrowedSubmissionRunnerContext(t.Context(), store, observe, td, req, meta, meta.RunnerExecutable, meta.RunnerExecutable)
			if !errors.Is(err, want) {
				t.Fatalf("%s maintenance lock was not refused: %v", change, err)
			}
			var fact *task.ControlFactError
			if change != "replaced" && (!errors.As(err, &fact) || fact.Name != ".maintenance.lock") {
				t.Fatalf("%s maintenance lock lost its evidence fact: %v", change, err)
			}
		})
	}
}

func changeMaintenanceLock(t *testing.T, lock, change string) {
	t.Helper()
	if change == "unsafe-mode" {
		if err := os.Chmod(lock, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if change == "replaced" {
		writeAppTestFile(t, lock, nil)
	}
}
