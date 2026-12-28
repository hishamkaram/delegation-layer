package capture

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote/payload/capturerecord"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	filereceipt "github.com/hishamkaram/delegation-layer/internal/remotefiles/capture/receipt"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// capturedJournal is a completed capture whose journal records a test
// rewrites as a different winner.
type capturedJournal struct {
	store *taskdir.Store
	td    *taskdir.TaskDir
	id    string
	dir   string
}

func newCapturedJournal(t *testing.T) capturedJournal {
	t.Helper()
	ctx := transferbudget.Context(t)
	store, td, request := newRemoteCaptureTask(t)
	if err := os.WriteFile(filepath.Join(request.CanonicalCwd, "result.txt"), []byte("sealed output"), 0o600); err != nil {
		t.Fatal(err)
	}
	taskfixture.SeedClosure(t, td)
	if _, err := CaptureOutputs(ctx, store, td); err != nil {
		t.Fatal(err)
	}
	return capturedJournal{store: store, td: td, id: request.TaskID, dir: filepath.Join(store.Root, "remote-captures", request.TaskID)}
}

// rewrite decodes record name, applies change and publishes the result in
// its place; a nil change only removes it.
func rewrite[T any](t *testing.T, c capturedJournal, name string, change func(*T)) {
	t.Helper()
	ctx := transferbudget.Context(t)
	journal, err := c.store.OpenRemoteCaptureContext(ctx, c.id, false)
	if err != nil {
		t.Fatal(err)
	}
	var value T
	err = journal.ReadWithLock(ctx, taskdir.ObserveControlReads, func(tx *taskdir.ControlTransaction) error {
		return tx.Read(name, &value)
	})
	if err == nil {
		err = os.Remove(filepath.Join(c.dir, name))
	}
	if err == nil && change != nil {
		change(&value)
		_, err = journal.PutContext(ctx, name, value)
	}
	if err = errors.Join(err, journal.Close()); err != nil {
		t.Fatal(err)
	}
}

func (c capturedJournal) capture(t *testing.T) error {
	t.Helper()
	ctx := transferbudget.Context(t)
	receipt, err := CaptureOutputs(ctx, c.store, c.td)
	if err != nil && !reflect.DeepEqual(receipt, filereceipt.Receipt{}) {
		t.Errorf("capture returned receipt %+v beside its refusal %v", receipt, err)
	}
	return err
}

// A resumed capture whose saved start carries a deadline other than its
// budget refuses it as an evidence fault only once the start is proven.
func TestCaptureDeadlineFaultIsReportedOnlyOnceProven(t *testing.T) {
	captured := newCapturedJournal(t)
	rewrite[capturerecord.Start](t, captured, "complete.json", nil)
	rewrite(t, captured, "started.json", func(r *capturerecord.Start) { r.Deadline = r.CapturedAt })
	prooffixture.AssertVerdict(t, captured.store, captured.dir, task.ErrEvidenceFault, func() error {
		return captured.capture(t)
	})
}

// A capture refuses capture records of another task or output set only once
// the records are proven.
func TestCaptureMismatchIsReportedOnlyOnceProven(t *testing.T) {
	cases := map[string]func(*testing.T, capturedJournal){
		"completion": func(t *testing.T, c capturedJournal) {
			rewrite(t, c, "complete.json", func(r *capturerecord.Start) { r.Count++ })
		},
		"start": func(t *testing.T, c capturedJournal) {
			rewrite[capturerecord.Start](t, c, "complete.json", nil)
			rewrite(t, c, "started.json", func(r *capturerecord.Start) { r.Provenance.InputSHA256 = strings.Repeat("f", 64) })
		},
		"captured file": func(t *testing.T, c capturedJournal) {
			rewrite(t, c, "file-00000.json", func(r *filereceipt.CapturedFile) { r.Path = "elsewhere" })
		},
		"resumed file": func(t *testing.T, c capturedJournal) {
			rewrite[capturerecord.Start](t, c, "complete.json", nil)
			rewrite(t, c, "file-00000.json", func(r *filereceipt.CapturedFile) { r.Path = "elsewhere" })
		},
	}
	for name, mismatch := range cases {
		t.Run(name, func(t *testing.T) {
			captured := newCapturedJournal(t)
			mismatch(t, captured)
			prooffixture.AssertVerdict(t, captured.store, captured.dir, taskfault.ErrIdentityMismatch, func() error {
				return captured.capture(t)
			})
		})
	}
}
