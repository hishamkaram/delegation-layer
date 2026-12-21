package taskdir

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
)

func TestPreparedIdentityAndStartBudget(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	if _, err := td.PrepareStart(int64(2 * time.Minute)); !errors.Is(err, task.ErrRequestConflict) {
		t.Fatal(err)
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "provider.start"))
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "raw"))
	req, meta, err := td.PreparedRecords()
	testassert.Must(t, err)
	p, err := td.PrepareSubmission(meta.SupervisorConfig)
	testassert.Must(t, err)
	testassert.Must(t, p.Release())
	original := testfiles.Read(t, filepath.Join(td.Dir, "meta.json"))
	testassert.Must(t, os.Remove(filepath.Join(td.Dir, "meta.json")))
	meta.PublisherBuild = "replacement"
	_, err = s.CreateTask(td.TaskID, req, []byte("hello brief"), meta)
	if !errors.Is(err, task.ErrInvariantFault) {
		t.Fatalf("guarded repair %v", err)
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "meta.json"))
	testfiles.Write(t, filepath.Join(td.Dir, "meta.json"), original)
	var changed taskmeta.MetaRecord
	testassert.Must(t, controlrecord.DecodeStrict(original, &changed))
	changed.PublisherBuild = "changed"
	data, err := controlrecord.MarshalCanonical(changed)
	testassert.Must(t, err)
	testfiles.Write(t, filepath.Join(td.Dir, "meta.json"), data)
	_, err = td.PrepareStart(0)
	if !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("changed guarded metadata %v", err)
	}
}

func TestStartProvesConflictingBudget(t *testing.T) {
	fixtureStore := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, fixtureStore.RootID, fixtureStore.CreateTask)
	req, _, err := td.PreparedRecords()
	testassert.Must(t, err)
	start := func() error {
		permit, startErr := td.PrepareStart(req.BudgetNanos + 1)
		if permit != nil {
			t.Fatalf("granted a different budget: %v", permit.Release())
		}
		return startErr
	}
	td.store.SetFaultInjector(prooffixture.FailRecords(td.Dir))
	t.Cleanup(func() { td.store.SetFaultInjector(nil) })
	if err = start(); !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrRequestConflict) {
		t.Errorf("unproven budget = %v", err)
	}
	td.store.SetFaultInjector(nil)
	if err = start(); !errors.Is(err, task.ErrRequestConflict) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("proven budget mismatch = %v", err)
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "provider.start"))
}
