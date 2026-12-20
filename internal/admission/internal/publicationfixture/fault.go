package publicationfixture

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"golang.org/x/sys/unix"
)

// A published record can be readable on a fresh handle even though this
// operation still owns the lease whose release failed.
type Fault struct {
	faultfixture.BaseFaultInjector
	record    string
	linkErr   error
	refused   bool
	published bool
	before    bool // fail the launch check while the receipt is still absent
	after     bool // let the receipt unlock succeed, then fail the recheck
	cleanup   bool
	unlocks   int
}

func (*Fault) OnLockFileBarrier(string) error      { return nil }
func (*Fault) OnLockParentDirBarrier(string) error { return nil }

func (f *Fault) OnLink(_, dest string) error {
	if f.linkErr != nil && !f.refused && filepath.Base(dest) == f.record {
		f.refused = true
		return f.linkErr
	}
	return nil
}

func (f *Fault) OnAfterLinkDirBarrier(dest string) error {
	if filepath.Base(dest) == f.record {
		f.published = true
	}
	return nil
}

func (f *Fault) OnFlock(path string, operation int) error {
	if (f.published || f.before) && operation == unix.LOCK_UN && filepath.Base(path) == ".operation.lock" {
		if f.after {
			f.after = false
			return nil
		}
		f.unlocks++
		if f.unlocks == 1 {
			return unix.EIO
		}
	}
	return nil
}

func (f *Fault) OnCleanupDestination(dest, _ string) error {
	if f.cleanup && filepath.Base(dest) == f.record {
		return unix.EACCES
	}
	return nil
}

func (f *Fault) CheckRelease(t *testing.T, ctx context.Context, op *inspectionop.Operation, err error) {
	t.Helper()
	if f.linkErr != nil {
		if !f.refused || f.published || !errors.Is(err, f.linkErr) || ctx.Err() != nil {
			t.Errorf("link: refused=%t published=%t err=%v ctx=%v", f.refused, f.published, err, ctx.Err())
		}
		if closeErr := op.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
	} else {
		f.checkUnlock(t, ctx, op, err)
	}
}

func (f *Fault) checkUnlock(t *testing.T, ctx context.Context, op *inspectionop.Operation, err error) {
	t.Helper()
	wantPublished := !f.before
	if f.published != wantPublished || f.unlocks != 1 || !errors.Is(err, unix.EIO) || ctx.Err() != nil {
		t.Errorf("journal: published=%t unlocks=%d err=%v ctx=%v", f.published, f.unlocks, err, ctx.Err())
	}
	if f.cleanup && (!errors.Is(err, task.ErrStageCleanup) || !errors.Is(err, unix.EACCES)) {
		t.Errorf("lost independent stage cleanup fault: %v", err)
	}
	if closeErr := op.Close(); closeErr != nil || f.unlocks != 2 {
		t.Fatalf("release: unlocks=%d err=%v", f.unlocks, closeErr)
	}
}

// Failure selects the write or lock boundary to fail for one record.
type Failure struct {
	Record                 string
	LinkErr                error
	Before, After, Cleanup bool
}

func (f Failure) Inject() *Fault {
	return &Fault{record: f.Record, linkErr: f.LinkErr, before: f.Before, after: f.After, cleanup: f.Cleanup}
}

func (f *Fault) Refused() bool { return f.refused }
func (f *Fault) Unlocks() int  { return f.unlocks }
