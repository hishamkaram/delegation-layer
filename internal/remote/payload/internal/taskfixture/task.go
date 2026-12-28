package taskfixture

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Complete(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	permit, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if e := permit.Release(); e != nil {
			t.Error(e)
		}
	})
	for _, operation := range []func() error{permit.Consume, func() error { return td.RecordStarted(0) }, func() error { return td.WriteRawFiles("answer\n", "") }} {
		if err = operation(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef()); err != nil {
		t.Fatal(err)
	}
	if err = permit.Release(); err != nil {
		t.Fatal(err)
	}
	SeedClosure(t, td)
	if outcome, cleanup, e := td.Collect(predicateref.FixturePredicateRef()); e != nil || cleanup != nil || outcome == nil {
		t.Fatalf("fixture did not finish: outcome=%+v error=%v", outcome, errors.Join(e, cleanup))
	}
}

func Reader(t *testing.T, store *taskdir.Store) *taskdir.ReadOnlyStore {
	t.Helper()
	ctx := transferbudget.Context(t)
	reader, err := store.RemoteReader(ctx, store.Root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if e := reader.Close(); e != nil {
			t.Error(e)
		}
	})
	return reader
}
