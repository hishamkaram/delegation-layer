package taskdir

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func TestPermitCopiesAndRelease(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	_, meta, err := td.PreparedRecords()
	testassert.Must(t, err)
	p, err := td.PrepareSubmission(meta.SupervisorConfig)
	testassert.Must(t, err)
	copied := *p
	testassert.Must(t, p.Consume())
	if err = copied.Consume(); !errors.Is(err, task.ErrPermitAlreadyUsed) {
		t.Fatal(err)
	}
	testassert.Must(t, p.Release())
	td2 := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	_, meta, err = td2.PreparedRecords()
	testassert.Must(t, err)
	q, err := td2.PrepareSubmission(meta.SupervisorConfig)
	testassert.Must(t, err)
	testassert.Must(t, q.Release())
	if err = q.Consume(); !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatal(err)
	}
	start, err := td.PrepareStart(0)
	testassert.Must(t, err)
	startCopy := *start
	leaseCopy := *start.RunnerLease()
	testassert.Must(t, leaseCopy.Release())
	if err = startCopy.Consume(); !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatal(err)
	}
	var zero StartPermit
	if err = zero.Consume(); !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatal(err)
	}
}
