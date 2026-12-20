package cancelcmd_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/stop/cancelcmd"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/prooffixture"
)

// A cancellation decides on the task's own records, a terminal one ending it
// without a stored stop, so it proves those records first: with their barrier
// failing it reports the uncertainty and writes nothing.
func TestCancelProvesTaskRecordsBeforeDeciding(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	cancel := func() (cancelcmd.Cancellation, error) {
		return cancelcmd.CancelWithRequestIDContext(context.Background(), store.Root, td, "", pueue.Options{}, installation.ExecutableLookup{}, nil)
	}

	store.SetFaultInjector(prooffixture.FailDirectory(td.Dir))
	result, err := cancel()
	store.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || result.Inspection != nil || result.Stop != nil {
		t.Fatalf("cancel over unproven task records = %+v, %v; want uncertain durability and no result", result, err)
	}
	if _, statErr := os.Lstat(filepath.Join(td.Dir, "stop")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("cancel wrote stop state before proving the task records: %v", statErr)
	}
	result, err = cancel()
	if err != nil || result.Stop == nil || !result.StopsRead || len(result.Stops) != 1 || result.Stops[0].Request == nil {
		t.Fatalf("cancel after the barrier recovered = %+v, %v; want one stored stop request and no error", result, err)
	}
}

// A cancellation of a published task ends without a stored stop only once the
// terminal record is proven; with the proof failing it reports the uncertainty.
func TestCancelProvesTheTerminalRecordItEndsOn(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	if _, cleanupErr, err := td.Collect(predicateref.FixturePredicateRef()); errors.Join(cleanupErr, err) != nil {
		t.Fatal(errors.Join(cleanupErr, err))
	}
	cancel := func() (cancelcmd.Cancellation, error) {
		return cancelcmd.CancelWithRequestIDContext(context.Background(), store.Root, td, "", pueue.Options{}, installation.ExecutableLookup{}, nil)
	}

	store.SetFaultInjector(prooffixture.FailDirectory(td.Dir))
	_, err := cancel()
	store.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("cancel over an unproven terminal record = %v, want uncertain durability", err)
	}
	result, err := cancel()
	if err != nil || result.Inspection == nil || !result.Inspection.Terminal() {
		t.Fatalf("cancel of a proven terminal task = %+v, %v; want the terminal inspection and no error", result, err)
	}
	if _, statErr := os.Lstat(filepath.Join(td.Dir, "stop")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("cancel of a terminal task stored a stop: %v", statErr)
	}
}

// lateWinnerFault publishes a hidden outcome at one hook, after the
// cancellation's initial inspection found the task running, and then refuses
// one proof of it while armed.
type lateWinnerFault struct {
	faultfixture.BaseFaultInjector
	taskDir, hidden string
	revealAt        string // "initial" or "lifetime"
	refuse          string // "acknowledgment" or "directory"
	armed, revealed bool
	refused         int
}

func (f *lateWinnerFault) reveal() error {
	f.revealed = true
	return os.Rename(f.hidden, filepath.Join(f.taskDir, "outcome.json"))
}

func (f *lateWinnerFault) OnDirBarrier(path string) error {
	switch {
	case !f.revealed && f.revealAt == "initial" && path == f.taskDir:
		return f.reveal()
	case !f.revealed && f.revealAt == "lifetime" && path == filepath.Join(f.taskDir, "lifetime"):
		return f.reveal()
	case f.armed && f.revealed && f.refuse == "directory" && path == f.taskDir:
		f.refused++
		return errors.New("injected task directory barrier failure")
	}
	return nil
}

func (f *lateWinnerFault) OnPostLinkDirBarrier(path string) error {
	if f.armed && f.revealed && f.refuse == "acknowledgment" && path == filepath.Join(f.taskDir, "outcome.json") {
		f.refused++
		return errors.New("injected outcome acknowledgment failure")
	}
	return nil
}

// A winner published after the cancellation's initial inspection is reported
// only once proven: when the stop finds it (race), when the stop's own proof of
// it fails, and when it appears after a successful stop (final snapshot). With
// the proof failing no terminal inspection accompanies the uncertainty; a
// later cancellation proves and reports it.
func TestCancelProvesAWinnerPublishedAfterItsInitialInspection(t *testing.T) {
	for _, tc := range []struct{ name, revealAt, refuse string }{
		{"race", "initial", "directory"},
		{"stop acknowledgment", "initial", "acknowledgment"},
		{"final snapshot", "lifetime", "directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
			t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
			if _, cleanupErr, err := td.Collect(predicateref.FixturePredicateRef()); errors.Join(cleanupErr, err) != nil {
				t.Fatal(errors.Join(cleanupErr, err))
			}
			hidden := filepath.Join(filepath.Dir(td.Dir), "hidden-outcome.json")
			if err := os.Rename(filepath.Join(td.Dir, "outcome.json"), hidden); err != nil {
				t.Fatal(err)
			}
			fault := &lateWinnerFault{taskDir: td.Dir, hidden: hidden, revealAt: tc.revealAt, refuse: tc.refuse, armed: true}
			store.SetFaultInjector(fault)
			t.Cleanup(func() { store.SetFaultInjector(nil) })
			cancel := func() (cancelcmd.Cancellation, error) {
				return cancelcmd.CancelWithRequestIDContext(context.Background(), store.Root, td, "", pueue.Options{}, installation.ExecutableLookup{}, nil)
			}

			result, err := cancel()
			if !errors.Is(err, prooferr.ErrUncertainDurability) || fault.refused != 1 || (result.Inspection != nil && result.Inspection.Terminal()) {
				t.Fatalf("cancel over an unproven late winner = %+v, %v after %d refused proofs; want uncertain durability and no terminal inspection", result, err, fault.refused)
			}
			if tc.refuse == "acknowledgment" && result.Stop != nil {
				t.Fatalf("cancel reported a stop beside its failed proof: %+v", result.Stop)
			}
			fault.armed = false
			result, err = cancel()
			if err != nil || result.Inspection == nil || !result.Inspection.Terminal() {
				t.Fatalf("cancel over a proven winner = %+v, %v; want the terminal inspection", result, err)
			}
		})
	}
}

func TestCancelProvesLateWinnerWithMissingDependency(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
	winner, cleanup, err := td.Collect(predicateref.FixturePredicateRef())
	if errors.Join(cleanup, err) != nil {
		t.Fatal(errors.Join(cleanup, err))
	}
	hidden := filepath.Join(filepath.Dir(td.Dir), "hidden-outcome.json")
	if err = os.Rename(filepath.Join(td.Dir, "outcome.json"), hidden); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(td.Dir, winner.Payload.Basename)
	if err = os.Rename(path, path+".original"); err != nil {
		t.Fatal(err)
	}
	fault := &lateWinnerFault{taskDir: td.Dir, hidden: hidden, revealAt: "lifetime", refuse: "directory", armed: true}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	cancel := func() (cancelcmd.Cancellation, error) {
		return cancelcmd.CancelWithRequestIDContext(t.Context(), store.Root, td, "", pueue.Options{}, installation.ExecutableLookup{}, nil)
	}
	result, err := cancel()
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, syscall.ENOENT) || fault.refused != 1 || result.Inspection.Terminal() {
		t.Fatalf("late dependency fault = %+v, %v after %d refused proofs", result, err, fault.refused)
	}
	fault.armed = false
	if _, err = cancel(); !errors.Is(err, task.ErrEvidenceFault) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("proven late dependency fault = %v", err)
	}
	if err = os.Rename(path+".original", path); err != nil {
		t.Fatal(err)
	}
	result, err = cancel()
	if err != nil || !result.Inspection.Terminal() {
		t.Fatalf("restored winner = %+v, %v", result, err)
	}
}

// A cancellation reports no terminal evidence from an incomplete inspection:
// with the published task's alternate payload unreadable it returns the
// failure and no inspection, and once readable it ends on the winner.
func TestCancelReportsNoWinnerFromAnIncompleteInspection(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	winner, cleanupErr, err := td.Collect(predicateref.FixturePredicateRef())
	if errors.Join(cleanupErr, err) != nil {
		t.Fatal(errors.Join(cleanupErr, err))
	}
	other := "publish.reject"
	if winner.Payload.Basename == other {
		other = "result.txt"
	}
	extra := filepath.Join(td.Dir, other)
	if err = os.WriteFile(extra, []byte("extra"), 0o000); err != nil {
		t.Fatal(err)
	}
	cancel := func() (cancelcmd.Cancellation, error) {
		return cancelcmd.CancelWithRequestIDContext(context.Background(), store.Root, td, "", pueue.Options{}, installation.ExecutableLookup{}, nil)
	}
	result, err := cancel()
	if err == nil || result.Inspection != nil || result.Stop != nil {
		t.Fatalf("cancel over an incomplete inspection = %+v, %v; want the failure and no terminal evidence", result, err)
	}
	if err = os.Chmod(extra, 0o600); err != nil {
		t.Fatal(err)
	}
	result, err = cancel()
	if err != nil || !result.Inspection.Terminal() {
		t.Fatalf("cancel over a complete inspection = %+v, %v; want the terminal winner", result, err)
	}
}
