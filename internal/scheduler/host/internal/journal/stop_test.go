package journal

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/statefixture"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// hostProofCounter counts the proofs of the scheduler host record directory.
type hostProofCounter struct {
	faultfixture.BaseFaultInjector
	directory string
	proofs    int
}

func (c *hostProofCounter) OnDirBarrier(path string) error {
	if path == c.directory {
		c.proofs++
	}
	return nil
}

// cancellingStopReader reads the real store and cancels the wait once the
// stop record has been read polls times, so the poll count is exact.
type cancellingStopReader struct {
	*taskdir.ReadOnlyStore
	polls     int
	stopReads int
	cancel    context.CancelFunc
}

func (r *cancellingStopReader) ReadSchedulerHostRecordContext(ctx context.Context, name string) ([]byte, error) {
	if strings.HasPrefix(name, "stop-") {
		r.stopReads++
		if r.stopReads == r.polls {
			defer r.cancel()
		}
	}
	return r.ReadOnlyStore.ReadSchedulerHostRecordContext(ctx, name)
}

// A stop waits for the host's closure by polling. The create-once stop record
// is proven durable by the first poll that reads it; later polls of the same
// wait read it again and issue no barrier. The closure, published later, gets
// its own proof.
func TestStopWaitProvesTheStopRecordOncePerWait(t *testing.T) {
	store := statefixture.StateStore(t)
	journal, err := store.OpenSchedulerHostContext(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := journal.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	epoch := Epoch{RootID: store.RootID, Sequence: 1, Epoch: strings.Repeat("e", 32), Host: protocol.Identity{PID: 1, StartToken: "exact"}}
	stop := Stop{RootID: epoch.RootID, Epoch: epoch.Epoch, Host: epoch.Host}
	if _, err = Publish(t.Context(), journal, StopName(epoch.Sequence), stop); err != nil {
		t.Fatal(err)
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	counter := &hostProofCounter{directory: filepath.Join(store.Root, "scheduler-host")}
	reader.SetFaultInjector(counter)
	t.Cleanup(func() { reader.SetFaultInjector(nil) })

	const polls = 3
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	polling := &cancellingStopReader{ReadOnlyStore: reader, polls: polls, cancel: cancel}
	pending, err := AwaitStoppedFence(ctx, polling, epoch)
	if !pending.Accepted || !errors.Is(err, protocol.ErrPending) || polling.stopReads != polls || counter.proofs != 1 {
		t.Fatalf("pending wait = %+v, %v after %d polls and %d proofs; want an accepted pending stop proven once", pending, err, polling.stopReads, counter.proofs)
	}

	if _, err = Publish(t.Context(), journal, ClosedName(epoch.Sequence), Closed{Stop: stop}); err != nil {
		t.Fatal(err)
	}
	counter.proofs = 0
	closed, err := AwaitStoppedFence(t.Context(), reader, epoch)
	if err != nil || !closed.Accepted || counter.proofs != 2 {
		t.Fatalf("closed wait = %+v, %v after %d proofs; want the stop and its closure each proven", closed, err, counter.proofs)
	}
}

// replacingStopReader reads the real store. Before the second read of the
// stop record, after the first poll has proven it, it replaces that record
// with different bytes of the same value.
type replacingStopReader struct {
	*taskdir.ReadOnlyStore
	path      string
	stopReads int
	proven    []byte
	replace   func(path string, data []byte) error
	replaced  error
}

func (r *replacingStopReader) ReadSchedulerHostRecordContext(ctx context.Context, name string) ([]byte, error) {
	if !strings.HasPrefix(name, "stop-") {
		return r.ReadOnlyStore.ReadSchedulerHostRecordContext(ctx, name)
	}
	r.stopReads++
	if r.stopReads == 2 {
		r.replaced = r.replace(r.path, r.proven)
	}
	data, err := r.ReadOnlyStore.ReadSchedulerHostRecordContext(ctx, name)
	if r.stopReads == 1 {
		r.proven = data
	}
	return data, err
}

// The wait skips the stop record's proof only for the exact bytes it already
// proved. Bytes that decode to the same record but differ from the proven
// ones are verified again and refused as an evidence fault.
func TestStopWaitVerifiesStopBytesThatDifferFromTheProvenOnes(t *testing.T) {
	store := statefixture.StateStore(t)
	journal, err := store.OpenSchedulerHostContext(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := journal.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	epoch := Epoch{RootID: store.RootID, Sequence: 1, Epoch: strings.Repeat("e", 32), Host: protocol.Identity{PID: 1, StartToken: "exact"}}
	stop := Stop{RootID: epoch.RootID, Epoch: epoch.Epoch, Host: epoch.Host}
	if _, err = Publish(t.Context(), journal, StopName(epoch.Sequence), stop); err != nil {
		t.Fatal(err)
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	replacing := &replacingStopReader{
		ReadOnlyStore: reader,
		path:          filepath.Join(store.Root, "scheduler-host", StopName(epoch.Sequence)),
		replace: func(path string, data []byte) error {
			if removeErr := os.Remove(path); removeErr != nil {
				return removeErr
			}
			return os.WriteFile(path, append(append([]byte(nil), data...), '\n'), 0o600)
		},
	}
	_, err = AwaitStoppedFence(ctx, replacing, epoch)
	if replacing.replaced != nil {
		t.Fatal(replacing.replaced)
	}
	if !errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, protocol.ErrPending) || replacing.stopReads != 2 {
		t.Fatalf("wait over replaced stop bytes = %v after %d reads; want an evidence fault on the second read", err, replacing.stopReads)
	}
}
