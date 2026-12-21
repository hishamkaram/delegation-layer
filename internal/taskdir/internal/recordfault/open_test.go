package recordfault_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/boundedio"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/privatefile"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stopbinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"golang.org/x/sys/unix"
)

// Already closed descriptors give deterministic native close failures without
// replacing the store's open methods or intercepting OS calls.
func TestControlProofKeepsOnlyTheFailedOpenCleanup(t *testing.T) {
	store, journal := controlfixture.Open(t, taskdir.InitStore)
	_, err := journal.Put("parent.json", controlfixture.Record{Request: "ready"})
	testassert.Must(t, err)
	dir := controlfixture.GroupPath(store.Root)
	parent, err := os.Open(dir)
	testassert.Must(t, err)
	testassert.Must(t, parent.Close())
	leaf, err := os.Open(filepath.Join(dir, "parent.json"))
	testassert.Must(t, err)
	testassert.Must(t, leaf.Close())

	_, missing := privatefile.FinishOpen(parent, nil, os.ErrNotExist)
	_, symlink := privatefile.FinishOpen(parent, nil, unix.ELOOP)
	_, unsafe := privatefile.FinishOpen(parent, leaf, task.ErrEvidenceFault)
	fact := recordfault.Fact(store.Root, store.RootID, leaf.Name(), recordfault.Open(unsafe))
	if !recordfault.IOFailed(fact) || task.RecordAbsent(missing) {
		t.Error("descriptor failure was lost at the record boundary")
	}
	for _, tc := range []struct {
		name           string
		fault, finding error
		closes         int
	}{
		{"missing", missing, os.ErrNotExist, 1},
		{"symlink", symlink, unix.ELOOP, 1},
		{"control fact", fact, task.ErrEvidenceFault, 2},
		{"unmarked join", errors.Join(os.ErrNotExist, os.ErrClosed), os.ErrNotExist, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := func() error {
				return journal.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
					var record controlfixture.Record
					if readErr := tx.Read("parent.json", &record); readErr != nil {
						return readErr
					}
					return tx.Refuse(tx.IndependentNative(tc.fault))
				})
			}
			fault := &prooffixture.VerificationFault{FailAt: "directory", Failure: errors.New("proof failed")}
			store.SetFaultInjector(fault)
			t.Cleanup(func() { store.SetFaultInjector(nil) })
			err := run()
			var observed *controlfact.ControlFactError
			if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, tc.finding) || errors.As(err, &observed) || closeCount(err) != tc.closes {
				t.Errorf("unproven open retained %d close failures, want %d and no verdict: %v", closeCount(err), tc.closes, err)
			}
			store.SetFaultInjector(nil)
			err = run()
			if !errors.Is(err, tc.finding) || errors.Is(err, prooferr.ErrUncertainDurability) || closeCount(err) != closeCount(tc.fault) {
				t.Errorf("proven open changed its finding or failures: %v", err)
			}
			requireSameFact(t, tc.fault, err)
		})
	}
}

func requireSameFact(t *testing.T, original, err error) {
	t.Helper()
	var before, after *controlfact.ControlFactError
	if errors.As(original, &before) && (!errors.As(err, &after) || after.ReasonCode != "evidence_unreadable" || before.Error() != after.Error()) {
		t.Errorf("proven refusal lost the control fact: %v", err)
	}
}

func closeCount(err error) int {
	count := 0
	prooferr.AnyErrorNode(err, func(cause error) bool {
		if prooferr.ExactCause(cause, os.ErrClosed) {
			count++
		}
		return false
	})
	return count
}

func TestReadCleanupRetainsTheCloseOnceAndSeparatesContent(t *testing.T) {
	file, err := os.Open(t.TempDir())
	testassert.Must(t, err)
	testassert.Must(t, file.Close())
	oversize := recordfault.Content(controlrecord.ErrControlRecordTooBig)
	failed := privatefile.FinishRead(file, oversize, recordfault.IO)
	fact := recordfault.Fact(file.Name(), "root", file.Name(), failed)
	marks := 0
	marked := recordfault.MarkCleanup(fact, func(cause error) error {
		marks++
		if !errors.Is(cause, os.ErrClosed) || errors.Is(cause, controlrecord.ErrControlRecordTooBig) {
			t.Errorf("marked anything other than the native close: %v", cause)
		}
		return cause
	})
	if marks != 1 || !recordfault.ContentFailed(marked) || closeCount(marked) != 1 || marked.Error() != fact.Error() {
		t.Errorf("changed the original refusal: %v", marked)
	}
	native := recordfault.IOFaults(marked)
	if closeCount(native) != 1 || errors.Is(native, controlrecord.ErrControlRecordTooBig) {
		t.Fatalf("projected too much or lost the close: %v", native)
	}
	read := recordfault.IO(unix.EIO)
	both := recordfault.IOFaults(privatefile.FinishRead(file, read, recordfault.IO))
	if closeCount(both) != 1 || !errors.Is(both, unix.EIO) {
		t.Fatalf("independent read and close failures: %v", both)
	}
}

func TestBoundedReadRefusalKeepsCloseThroughStopBinding(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	file, err := os.Open(filepath.Join(td.Dir, "brief.md"))
	testassert.Must(t, err)
	_, readErr := boundedio.ReadBounded(file, 0)
	// Force a native close fault after the size verdict, before the task
	// directory is proven. The stop reader wraps this pair as one cause.
	testassert.Must(t, file.Close())
	failed := recordfault.Bounded(privatefile.FinishRead(file, readErr, recordfault.IO))
	for _, tc := range []struct {
		name    string
		refusal error
	}{
		{"direct", failed},
		{"stop", stopbinding.TaskFailure(failed)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probe := prooffixture.FailTaskDirectory(td.Dir)
			store.SetFaultInjector(probe)
			t.Cleanup(func() { store.SetFaultInjector(nil) })
			unproven := td.ProvePreparedRefusal(tc.refusal)
			if !errors.Is(unproven, prooferr.ErrUncertainDurability) || errors.Is(unproven, controlrecord.ErrControlRecordTooBig) || closeCount(unproven) != 1 {
				t.Errorf("failed proof must keep the close once and withhold the size verdict: %v", unproven)
			}
			probe.Recover()
			proven := td.ProvePreparedRefusal(tc.refusal)
			if errors.Is(proven, prooferr.ErrUncertainDurability) || !errors.Is(proven, controlrecord.ErrControlRecordTooBig) || closeCount(proven) != 1 {
				t.Errorf("proven refusal must retain both causes: %v", proven)
			}
			if dirs := probe.Barriers(); len(dirs) != 2 || dirs[0] != td.Dir || dirs[1] != td.Dir {
				t.Errorf("expected an independent task proof each time, got %v", dirs)
			}
		})
	}
}
