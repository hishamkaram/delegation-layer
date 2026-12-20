package priortermination

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/lifetimefixture"
)

type latePredecessorWinner struct {
	faultfixture.BaseFaultInjector
	dir, hidden string
	revealed    bool
	refused     int
}

func (f *latePredecessorWinner) OnDirBarrier(path string) error {
	if !f.revealed && path == filepath.Join(f.dir, "lifetime") {
		f.revealed = true
		return os.Rename(f.hidden, filepath.Join(f.dir, "outcome.json"))
	}
	if f.revealed && path == f.dir {
		f.refused++
		return syscall.EIO
	}
	return nil
}

// A collector can link a winner after the initial inspection of a sealed
// predecessor. A lost payload then disqualifies handoff on that winner.
func TestPredecessorProvesLateWinnerBeforeRefusingHandoff(t *testing.T) {
	store, td, req := testsupport.NewAppTestTask(t, true)
	lifetimefixture.RecordRecoverableLifetime(t, td, lifetimefixture.ClosureOrderBoot)
	lifetimefixture.CloseRunnerLifetime(t, td)
	winner, cleanup, err := td.Collect(predicateref.FixturePredicateRef())
	if errors.Join(cleanup, err) != nil {
		t.Fatal(errors.Join(cleanup, err))
	}
	fault := &latePredecessorWinner{dir: td.Dir, hidden: filepath.Join(filepath.Dir(td.Dir), "hidden-outcome")}
	if err = os.Rename(filepath.Join(td.Dir, "outcome.json"), fault.hidden); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(td.Dir, winner.Payload.Basename)
	if err = os.Rename(path, path+".hidden"); err != nil {
		t.Fatal(err)
	}
	check := func() error {
		return PredecessorTerminatedContext(t.Context(), store.Root, td, req, superroute.SupervisorOptions{})
	}
	store.SetFaultInjector(fault)
	err = check()
	store.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, syscall.EIO) ||
		errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, os.ErrNotExist) || fault.refused != 1 {
		t.Fatalf("late handoff = %v, refused proofs=%d", err, fault.refused)
	}
	if err = check(); !errors.Is(err, task.ErrEvidenceFault) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("proven missing dependency = %v", err)
	}
	if err = os.Rename(path+".hidden", path); err != nil {
		t.Fatal(err)
	}
	if err = check(); err != nil {
		t.Fatalf("restored handoff = %v", err)
	}
}
