package taskdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestControlTransactionVerifyContextMatchesRead(t *testing.T) {
	for _, lockName := range []string{"maintenance", "operation"} {
		t.Run(lockName, func(t *testing.T) {
			s, d := controlfixture.Open(t, InitStore)
			lock := d.lock
			if lockName == "maintenance" {
				lock = s.maintLock
			}
			testassert.Must(t, lock.LockEX(t.Context()))
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			err := d.WithLock(ctx, func(tx *ControlTransaction) error {
				t.Error("cancelled waiter entered the transaction")
				return tx.Verify("request.json", controlfixture.Record{})
			})
			testassert.Must(t, lock.Unlock())
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("transaction lost caller cancellation: %v", err)
			}
		})
	}
	t.Run("admitted-read", func(t *testing.T) {
		_, d := controlfixture.Open(t, InitStore)
		record := controlfixture.Record{Request: "group-binding"}
		_, err := d.Put("request.json", record)
		testassert.Must(t, err)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		testassert.Must(t, d.WithLock(ctx, func(tx *ControlTransaction) error {
			cancel()
			var got controlfixture.Record
			if err := tx.Read("request.json", &got); err != nil {
				return err
			}
			return tx.Verify("request.json", got)
		}))
	})
}

func TestControlTransactionVerifyRemainsValidWhileClosing(t *testing.T) {
	_, d := controlfixture.Open(t, InitStore)
	record := controlfixture.Record{Request: "group-binding"}
	_, err := d.Put("request.json", record)
	testassert.Must(t, err)
	closeDone := make(chan error, 1)
	err = d.WithLock(t.Context(), func(tx *ControlTransaction) error {
		go func() { closeDone <- d.Close() }()
		ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
		defer cancel()
		ticker := time.NewTicker(time.Millisecond)
		defer ticker.Stop()
		for {
			d.mu.Lock()
			closed := d.closed
			d.mu.Unlock()
			if closed {
				return tx.Verify("request.json", record)
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
			}
		}
	})
	testassert.Must(t, <-closeDone)
	testassert.Must(t, err)
}

// Scheduler stop recovery proves the fence it read before deciding that it
// differs from, or exceeds, the expected bytes.
func TestSchedulerHostComparisonFollowsItsProof(t *testing.T) {
	for name, oversized := range map[string]bool{"different": false, "oversized": true} {
		t.Run(name, func(t *testing.T) {
			store := storefixture.Open(t, InitStore)
			control, err := store.OpenSchedulerHostContext(t.Context(), true)
			testassert.Must(t, err)
			t.Cleanup(func() { testassert.Must(t, control.Close()) })
			if oversized {
				testassert.Must(t, os.WriteFile(filepath.Join(store.Root, schedulerHostDirectory, "stop.json"), controlfixture.OversizedRecord(), 0o600))
			} else {
				_, err = control.Put("stop.json", controlfixture.Record{Request: "saved"})
				testassert.Must(t, err)
			}
			expected, err := controlrecord.MarshalCanonical(controlfixture.Record{Request: "expected"})
			testassert.Must(t, err)
			reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
			testassert.Must(t, err)
			t.Cleanup(func() { testassert.Must(t, reader.Close()) })
			prooffixture.RequireComparison(t, "scheduler fence verification", oversized, func() error {
				return reader.VerifySchedulerHostRecordContext(t.Context(), "stop.json", expected)
			}, func() func() {
				reader.store.faultInjector = &prooffixture.VerificationFault{FailAt: "directory", Failure: errors.New("injected barrier failure")}
				return func() { reader.store.faultInjector = nil }
			})
		})
	}
}
