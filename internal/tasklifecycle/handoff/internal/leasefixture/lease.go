package leasefixture

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"golang.org/x/sys/unix"
)

func Terminal(t *testing.T) (*taskdir.Store, *taskdir.TaskDir, *taskspec.TaskRecord, *taskoutcome.OutcomeRecord) {
	t.Helper()
	store, td, request := Claimed(t, true)
	outcome, cleanupErr, collectErr := td.Collect(predicateref.FixturePredicateRef())
	if err := errors.Join(cleanupErr, collectErr); err != nil || outcome == nil {
		t.Fatalf("terminal fixture did not publish: %v", err)
	}
	return store, td, request, outcome
}

func Claimed(t *testing.T, sealed bool) (*taskdir.Store, *taskdir.TaskDir, *taskspec.TaskRecord) {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		store.SetFaultInjector(nil)
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	prior := &taskspec.PriorSession{Provider: "fixture:test", ConversationID: "release-contention", PredecessorTaskID: strings.Repeat("a", 32)}
	td, request := testsupport.NewAppTaskInStore(t, store, strings.Repeat("b", 32), sealed, prior)
	if err = td.ClaimSession(request.Provider, prior.ConversationID); err != nil {
		t.Fatal(err)
	}
	return store, td, request
}

// Script defines the failures and callback timing for a single lock observer.
type Script struct {
	Failures      []error
	OnRun         func()
	OnMaintenance func()
}

func NewFault(script Script) *LockFault {
	return &LockFault{runFailures: script.Failures, onRun: script.OnRun, onMaintenance: script.OnMaintenance}
}

type LockFault struct {
	faultfixture.BaseFaultInjector
	runFailures   []error
	runCalls      int
	onRun         func()
	onMaintenance func()
}

func (f *LockFault) RunCalls() int { return f.runCalls }

func (f *LockFault) OnLockFileBarrier(string) error { return nil }

func (f *LockFault) OnLockParentDirBarrier(string) error { return nil }

func (f *LockFault) OnFlock(path string, operation int) error {
	if filepath.Base(path) == ".maintenance.lock" && operation != unix.LOCK_UN && f.onMaintenance != nil {
		f.onMaintenance()
	}
	if filepath.Base(path) != ".run.lock" || operation == unix.LOCK_UN {
		return nil
	}
	f.runCalls++
	if f.onRun != nil {
		f.onRun()
	}
	if len(f.runFailures) == 0 {
		return nil
	}
	err := f.runFailures[0]
	f.runFailures = f.runFailures[1:]
	return err
}
