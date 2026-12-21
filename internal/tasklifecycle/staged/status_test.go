package staged_test

import (
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/rowfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/queueidentity"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/staged"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

type recordBarriers struct {
	faultfixture.BaseFaultInjector
	names []string
}

func (b *recordBarriers) OnPostLinkDirBarrier(path string) error {
	b.names = append(b.names, filepath.Base(path))
	return nil
}

// A stale stashed observation and a matching receipt cannot turn a failed
// status command into a successful recovery. A later attempt can confirm the
// queued row without committing the receipt again or enqueueing more work.
func TestStagedRecoveryPreservesFailedStatusBeforeQueuedRace(t *testing.T) {
	store, template, _ := lifecyclefixture.NewAppTestTask(t, false)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, template) })
	td, req, client, log := rowfixture.BoundQueuedAfterStatusFailure(t, store, template)
	permit, err := td.PrepareSubmission(client.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(permit.Consume(), permit.Release()); err != nil {
		t.Fatal(err)
	}
	_, meta, spec, metaHash, err := td.PreparedIdentity()
	if err != nil {
		t.Fatal(err)
	}
	stale := queueobservation.Observation{
		Matched: true, State: queueprotocol.StateStashed, Group: "default",
		Identity: queueidentity.TaskIdentity(req, meta, spec, metaHash, nil),
		Binding:  client.Binding(), NumericTaskID: 7,
	}
	receipt, err := stale.Receipt()
	if err != nil {
		t.Fatal(err)
	}
	if err = td.RecordSupervisorReceipt(*receipt); err != nil {
		t.Fatal(err)
	}
	barriers := &recordBarriers{}
	store.SetFaultInjector(barriers)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	count := func(command string) int { return rowfixture.CommandCount(t, log, command) }
	before := count("status")
	row, err := staged.RecoverStagedSubmission(t.Context(), store.Root, td, client, stale)
	requireStatusFailure(t, row, err)
	if attempts := count("status") - before; attempts != 1 || len(barriers.names) != 0 {
		t.Errorf("continued after status failure: %d status calls, record barriers %v", attempts, barriers.names)
	}

	before = count("status")
	barriers.names = nil
	row, err = staged.RecoverStagedSubmission(t.Context(), store.Root, td, client, stale)
	requireQueuedRetry(t, row, err, count("status")-before, barriers.names)
	if count("add") != 0 || count("enqueue") != 0 {
		t.Error("recovery duplicated work for an already queued task")
	}
	if current, readErr := td.ReadSupervisorReceipt(); readErr != nil || current == nil || *current != *receipt {
		t.Fatalf("recovery changed the durable receipt: %v", readErr)
	}
}

func requireQueuedRetry(t *testing.T, row queueobservation.Observation, err error, attempts int, records []string) {
	t.Helper()
	if err != nil || !row.Matched || row.NumericTaskID != 7 || row.State != queueprotocol.StateQueued {
		t.Fatalf("clean retry: matched=%t id=%d state=%s err=%v", row.Matched, row.NumericTaskID, row.State, err)
	}
	if attempts != 2 || !slices.Equal(records, []string{"supervisor.ref.json"}) {
		t.Errorf("expected one queued race and one proven confirmation: %d status calls, barriers %v", attempts, records)
	}
}

func requireStatusFailure(t *testing.T, row queueobservation.Observation, err error) {
	t.Helper()
	var exit *exec.ExitError
	if !errors.Is(err, queueprotocol.ErrUnknown) || !errors.Is(err, commandstatus.ErrStatusOperational) ||
		!errors.Is(err, commandstatus.ErrStatusTransient) || !errors.As(err, &exit) || !exit.Exited() || exit.ExitCode() != 71 {
		t.Errorf("lost the status failure and its exit code: %v", err)
	}
	if row.Matched || row.Pending != nil {
		t.Errorf("completed failed status returned matched=%t pending=%t", row.Matched, row.Pending != nil)
	}
}
