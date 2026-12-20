package privatefile_test

import (
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/privatefile"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func TestFailedParentClosePreventsTransferAndAbsence(t *testing.T) {
	dir := t.TempDir()
	parent, err := os.Open(dir)
	testassert.Must(t, err)
	testassert.Must(t, parent.Close())
	leaf, err := os.CreateTemp(dir, "leaf")
	testassert.Must(t, err)
	got, err := privatefile.FinishOpen(parent, leaf, nil)
	if got != nil || !errors.Is(err, os.ErrClosed) {
		t.Errorf("unproven transfer: %v %v", got, err)
	}
	if _, err = leaf.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Errorf("unclaimed leaf descriptor: %v, cleanup %v", err, leaf.Close())
	}
	_, err = privatefile.FinishOpen(parent, nil, os.ErrNotExist)
	if task.RecordAbsent(err) || !errors.Is(err, os.ErrNotExist) || !errors.Is(err, os.ErrClosed) {
		t.Fatalf("incomplete absence: %v", err)
	}
}
