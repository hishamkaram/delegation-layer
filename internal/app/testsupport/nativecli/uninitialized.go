package nativecli

import (
	"context"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func (installation *Fixture) UninitializedRoot(t *testing.T, client, daemon string) *Fixture {
	t.Helper()
	f := New(t, client, daemon, installation.sourceRoot)
	f.SelectBin(installation.bin)
	store, err := taskdir.InitStoreWithPredicatesContext(t.Context(), f.root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	f.rootID = store.RootID
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	f.pinRoot(t)
	// A regression may unexpectedly initialize a resident/daemon. Arm the
	// existing runtime cleanup before the common fixture can delete its root;
	// unresolved native closure retains it. Deliberately malformed private files
	// alone are inert and do not grant runtime cleanup authority.
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), hanglimit.Duration)
		defer cancel()
		reader, openErr := taskdir.OpenReadOnlyStoreContext(ctx, f.root, predicate.Default())
		if openErr != nil {
			f.started = true
			t.Errorf("uninitialized fixture cleanup observation unavailable: %v", openErr)
			return
		}
		_, observeErr := reader.InfrastructureRecordNamesContext(ctx)
		closeErr := reader.Close()
		if closeErr != nil || !task.RecordAbsent(observeErr) {
			f.started = true
			f.CloseQuietDrain(t)
			if closeErr != nil {
				t.Error(closeErr)
			}
		}
	})
	return f
}
