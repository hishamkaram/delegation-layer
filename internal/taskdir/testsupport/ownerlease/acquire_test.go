package ownerlease_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"golang.org/x/sys/unix"
)

type rejectedOwner struct {
	faultfixture.Acquisition
	rollbacks int
}

func (f *rejectedOwner) OnFlock(path string, operation int) error {
	if filepath.Base(path) == lifetimepath.OwnerLockName && operation&unix.LOCK_EX != 0 {
		return f.Reject
	}
	err := f.Acquisition.OnFlock(path, operation)
	if err != nil && errors.Is(err, f.Unlock) {
		f.rollbacks++
		f.Unlock = nil
	}
	return err
}

func fixtureOwner(t *testing.T, kind string) (*taskdir.Store, func(context.Context) (*taskdir.LifetimeOwnerLease, error)) {
	t.Helper()
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	acquire := td.AcquireLifetimeOwner
	if kind == "control" {
		control, err := store.OpenInfrastructureContext(t.Context(), true)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := control.Close(); err != nil {
				t.Error(err)
			}
		})
		acquire = control.AcquireLifetimeOwner
	}
	return store, acquire
}

func TestFixtureAcquisitionSettlesPartialLeaseBeforeFailureReturns(t *testing.T) {
	for _, kind := range []string{"task", "control"} {
		t.Run(kind, func(t *testing.T) {
			store, acquire := fixtureOwner(t, kind)
			reject, unlock := errors.New("owner acquisition"), errors.New("maintenance unlock")
			fault := &rejectedOwner{Acquisition: faultfixture.Acquisition{Reject: reject, Unlock: unlock}}
			var lease *taskdir.LifetimeOwnerLease
			t.Cleanup(func() {
				store.SetFaultInjector(nil)
				if err := lease.Release(); err != nil {
					t.Error(err)
				}
			})
			store.SetFaultInjector(fault)
			var err error
			lease, err = ownerlease.Acquire(t.Context(), t, acquire)
			if !errors.Is(err, reject) || !errors.Is(err, unlock) || fault.rollbacks != 1 || lease == nil {
				t.Fatalf("partial acquisition and rollback fault not preserved: %v, rollbacks=%d", err, fault.rollbacks)
			}
			if lease.CleanupPending() {
				t.Error("failed fixture acquisition left maintenance locked before returning to caller")
			}
		})
	}
}

func TestFixtureAcquisitionCoversEarlyReturnWithoutShorteningOwnership(t *testing.T) {
	_, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	var lease *taskdir.LifetimeOwnerLease
	t.Cleanup(func() {
		if err := lease.Release(); err != nil {
			t.Error(err)
		}
	})
	t.Run("early return", func(t *testing.T) {
		var err error
		lease, err = ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
		if err != nil || !lease.CleanupPending() {
			t.Fatalf("owner never acquired: %v", err)
		}
	})
	if lease.CleanupPending() {
		t.Error("early fixture exit retained the lifetime lease")
	}
}
