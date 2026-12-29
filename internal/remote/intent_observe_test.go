package remote

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/remote/internal/testsupport/remotetest"
	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// A report of the create-once intent waits for no transaction: with another
// transaction holding the reference's operation lock it still returns the
// intent, while an acting read waits for that lock.
func TestObserveIntentIsNotBlockedByAHeldOperationLock(t *testing.T) {
	reference, _ := testReference(t)
	held, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- reference.records.ReadWithLock(context.Background(), taskdir.ObserveControlReads, func(*taskdir.ControlTransaction) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	released := false
	releaseLock := func() {
		if !released {
			released = true
			close(release)
			if err := <-done; err != nil {
				t.Error(err)
			}
		}
	}
	t.Cleanup(releaseLock)

	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	if observed, err := reference.ObserveIntent(ctx); err != nil || !reflect.DeepEqual(observed, remotetest.BriefIntent()) {
		t.Fatalf("reported intent under a held operation lock = %+v, %v; want the intent", observed, err)
	}
	acting, cancelActing := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancelActing()
	if _, err := reference.Intent(acting); err == nil {
		t.Fatal("acting intent read did not wait for the held operation lock")
	}
	releaseLock()
	if intent, err := reference.Intent(t.Context()); err != nil || !reflect.DeepEqual(intent, remotetest.BriefIntent()) {
		t.Fatalf("acting intent read after release = %+v, %v; want the intent", intent, err)
	}
}

// A replay of a different intent under a recorded ID is a conflict only once
// the recorded winner is proven: beside a failed proof it is uncertainty.
func TestDifferentIntentReplayIsAConflictOnlyOverAProvenWinner(t *testing.T) {
	reference, store := testReference(t)
	different := remotetest.BriefIntent()
	different.RemoteCwd = "/elsewhere"
	fault := &controlJournalFault{journal: filepath.Join(store.Root, "remote-refs", different.TaskID), armed: true}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	err := reference.SaveIntent(t.Context(), different, []byte("hello"))
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, protocol.ErrConflict) || fault.refused == 0 {
		t.Fatalf("different intent over an unproven winner = %v after %d refused proofs; want uncertainty without conflict", err, fault.refused)
	}
	fault.armed = false
	if err = reference.SaveIntent(t.Context(), different, []byte("hello")); !errors.Is(err, protocol.ErrConflict) {
		t.Fatalf("different intent over a proven winner = %v; want conflict", err)
	}
	if err = reference.SaveIntent(t.Context(), remotetest.BriefIntent(), []byte("hello")); err != nil {
		t.Fatalf("identical intent replay = %v; want acceptance", err)
	}
}
