package taskdir

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/stagename"
)

type retentionWriteFault struct {
	faultfixture.BaseFaultInjector
	stage, barrier error
}

func (f retentionWriteFault) OnStageBarrier(string) error { return f.stage }
func (f retentionWriteFault) OnDirBarrier(string) error   { return f.barrier }

func TestSchedulerRetentionReplacementIsScopedAndProven(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	ctx := t.Context()
	dir, err := store.OpenSchedulerHostContext(ctx, true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, dir.Close()) })
	other, err := store.OpenInspection(strings.Repeat("a", 32), true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, other.Close()) })
	change := func(value string) func(*ControlTransaction) error {
		return func(tx *ControlTransaction) error {
			return tx.ReplaceSchedulerRetention(controlfixture.Record{Request: value})
		}
	}
	if err = other.WithLock(ctx, change("wrong directory")); !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatalf("unrelated journal accepted a policy: %v", err)
	}
	if err = dir.TryObserve(ctx, change("read only")); !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatalf("read-only transaction accepted a policy: %v", err)
	}
	testassert.Must(t, dir.WithLock(ctx, change("previous")))
	failure := errors.New("checkpoint refused")
	store.SetFaultInjector(&retentionWriteFault{stage: failure})
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	if err = dir.WithLock(ctx, change("partial")); !errors.Is(err, failure) {
		t.Fatalf("lost stage failure: %v", err)
	}
	store.SetFaultInjector(nil)
	check := func(expected string) {
		t.Helper()
		testassert.Must(t, dir.WithLock(ctx, func(tx *ControlTransaction) error {
			return tx.Verify(SchedulerRetentionName, controlfixture.Record{Request: expected})
		}))
	}
	check("previous")
	store.SetFaultInjector(&retentionWriteFault{barrier: failure})
	err = dir.WithLock(ctx, change("published"))
	if !errors.Is(err, failure) || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("post-rename failure granted a checkpoint: %v", err)
	}
	store.SetFaultInjector(nil)
	check("published")
	entries, err := os.ReadDir(filepath.Join(store.Root, schedulerHostDirectory))
	testassert.Must(t, err)
	for _, entry := range entries {
		if stagename.Recognized(entry.Name()) {
			t.Fatalf("owned stage leaked: %s", entry.Name())
		}
	}
}
