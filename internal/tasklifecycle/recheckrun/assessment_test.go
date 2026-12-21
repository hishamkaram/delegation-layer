package recheckrun

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskrecheck "github.com/hishamkaram/delegation-layer/internal/task/recheck"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collectattempt"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

type recheckProofFault struct {
	faultfixture.BaseFaultInjector
	dir   string
	calls int
	fail  error
}

func (p *recheckProofFault) OnDirBarrier(path string) error {
	if path == p.dir {
		p.calls++
		return p.fail
	}
	return nil
}

func requireUnprovenRecheck(t *testing.T, result Reassessment, err error, proofs int) {
	t.Helper()
	if result.Inspection != nil || result.Assessment != nil || proofs != 1 || !errors.Is(err, prooferr.ErrUncertainDurability) ||
		!errors.Is(err, syscall.EIO) || errors.Is(err, syscall.ELOOP) || errors.Is(err, task.ErrEvidenceFault) ||
		errors.Is(err, task.ErrInvariantFault) || errors.Is(err, taskrecheck.ErrRecheckNotRejected) {
		t.Errorf("unproven inspection = %+v, %v with %d proofs, want only uncertainty and EIO", result, err, proofs)
	}
}

func TestRecheckProvesOutcomeDependencyBeforeEligibility(t *testing.T) {
	store, td, _ := testsupport.NewAppTestTask(t, true)
	published, err := collectattempt.CollectAttemptContext(t.Context(), td, predicateref.FixturePredicateRef())
	if err != nil || published == nil {
		t.Fatalf("publication = %v, %v", published, err)
	}
	path := filepath.Join(td.Dir, published.Payload.Basename)
	if err = os.Rename(path, path+".original"); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(path+".original", path); err != nil {
		t.Fatal(err)
	}

	probe := &recheckProofFault{dir: td.Dir, fail: syscall.EIO}
	store.SetFaultInjector(probe)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	result, err := Recheck(td, predicate.Default())
	requireUnprovenRecheck(t, result, err, probe.calls)
	probe.calls, probe.fail = 0, nil
	result, err = Recheck(td, predicate.Default())
	if result.Assessment != nil || result.Inspection.Terminal() || probe.calls != 1 || !errors.Is(err, task.ErrEvidenceFault) ||
		!errors.Is(err, syscall.ELOOP) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Errorf("proven retry = %+v, %v with %d proofs, want evidence fault and ELOOP", result, err, probe.calls)
	}
}
