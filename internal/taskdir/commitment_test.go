package taskdir

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stagefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func TestMatchingConnectorReadbackKeepsFailedUnlink(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	directory := filepath.Join(s.Root, "connector-commit")
	testassert.Must(t, s.mkdir(directory, nil))
	testassert.Must(t, s.maintLock.LockSH(t.Context()))
	t.Cleanup(func() { testassert.Must(t, s.maintLock.Unlock()) })
	commit := func() error {
		return s.commitConnectorRecordContext(t.Context(), directory, "record.json", []byte("{\"winner\":true}\n"))
	}
	s.SetFaultInjector(stagefixture.Inject(stagefixture.Cleanup | stagefixture.PostLink))
	err := commit()
	s.SetFaultInjector(nil)
	if !errors.Is(err, task.ErrStageCleanup) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("matching proven record with retained stage = %v", err)
	}
	testassert.Must(t, commit())
}

// A connector record commit that finds a different winner reports the
// conflict only once that winner is proven; a failed proof is uncertain
// durability, never an invariant fault.
func TestConnectorCommitConflictFollowsTheWinnerProof(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	directory := filepath.Join(s.Root, "connector-commit")
	testassert.Must(t, s.mkdir(directory, nil))
	testassert.Must(t, s.commitConnectorRecordContext(t.Context(), directory, "record.json", []byte("{\"winner\":true}\n")))
	commit := func() error {
		return s.commitConnectorRecordContext(t.Context(), directory, "record.json", []byte("{\"winner\":false}\n"))
	}
	s.SetFaultInjector(prooffixture.Fail(nil, []string{directory}))
	err := commit()
	s.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrInvariantFault) {
		t.Fatalf("commit over an unproven different winner = %v; want uncertain durability, not an invariant fault", err)
	}
	if err = commit(); !errors.Is(err, task.ErrInvariantFault) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("commit over a proven different winner = %v, want an invariant fault", err)
	}
}
