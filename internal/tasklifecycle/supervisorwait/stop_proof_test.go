package supervisorwait_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	stopfacts "github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/testsupport/stopfault"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/supervisorwait"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/budgetfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/storefixture"
)

// A watching collection records an owed budget-stop observation. When that
// record's proof fails as the watch expires, the failure is reported rather
// than deferred with the expiry to the next pass; the expiry alone still is.
func TestWatchingCollectionReportsAStopProofFailureJoinedWithItsExpiry(t *testing.T) {
	store := storefixture.NewStore(t)
	td, _ := testsupport.NewAppTaskInStore(t, store, strings.Repeat("c", 32), false, nil)
	budgetfixture.PrepareAppBudgetRecords(t, td)
	permit, err := td.PrepareStop("budget", "budget", time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(permit.Consume(), permit.Release()); err != nil {
		t.Fatal(err)
	}
	fault := stopfault.New(filepath.Join(td.Dir, "stop"))
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	recordErr := td.RecordStopObservationContext(t.Context(), "budget", stopfacts.StopObservationFacts{NumericTaskID: 7, State: "ended", Terminated: true})
	if !errors.Is(recordErr, prooferr.ErrUncertainDurability) || fault.Refused() != 1 {
		t.Fatalf("stop observation over a failed barrier = %v after %d refused barriers; want uncertain durability", recordErr, fault.Refused())
	}
	expired := errors.Join(recordErr, context.DeadlineExceeded)
	if err = supervisorwait.Resolve(t.Context(), expired); !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("expired pass with a failed stop proof = %v; want the uncertainty reported", err)
	}
	if err = supervisorwait.Resolve(t.Context(), context.DeadlineExceeded); err != nil {
		t.Fatalf("expired pass alone = %v; want it deferred to the next pass", err)
	}
}
