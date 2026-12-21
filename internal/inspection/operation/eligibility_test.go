package operation

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/nativefixture"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"

	settlementrecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/maintenance"

	"github.com/hishamkaram/delegation-layer/internal/inspection/internal/testutil/journaltest"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

var errRefusedBarrier = errors.New("injected refusal of every barrier")

// refuseEveryBarrier fails and counts every durability barrier hook, so a
// report that reaches any of them fails and shows a nonzero count.
type refuseEveryBarrier struct {
	faultfixture.BaseFaultInjector
	count int
}

func (r *refuseEveryBarrier) refuse() error {
	r.count++
	return errRefusedBarrier
}

func (r *refuseEveryBarrier) OnStageBarrier(string) error        { return r.refuse() }
func (r *refuseEveryBarrier) OnPostLinkDirBarrier(string) error  { return r.refuse() }
func (r *refuseEveryBarrier) OnAfterLinkDirBarrier(string) error { return r.refuse() }
func (r *refuseEveryBarrier) OnCleanupDirBarrier(string) error   { return r.refuse() }
func (r *refuseEveryBarrier) OnDirBarrier(string) error          { return r.refuse() }
func (r *refuseEveryBarrier) OnParentDirBarrier(string) error    { return r.refuse() }
func (r *refuseEveryBarrier) OnRawBarrier(string) error          { return r.refuse() }
func (r *refuseEveryBarrier) OnRawDirBarrier(string) error       { return r.refuse() }

// endedMaintenanceFixture is an eligible inspection whose queue row ended
// under its saved numeric target.
func endedMaintenanceFixture(t *testing.T) (*taskdir.Store, *Operation, taskdir.RootPin, settlementrecord.MaintenanceQueue) {
	t.Helper()
	store, op, pin, queue := nativeMaintenanceFixture(t)
	const numeric = int64(42)
	opfixture.Must(t, op.RecordReceipt(numeric))
	target := numeric
	queue.State, queue.NumericTaskID = settlementrecord.MaintenanceQueueEnded, &target
	return store, op, pin, queue
}

// A maintenance report over an ended queue row reads the saved receipt
// without proving it: every barrier refused, the report still succeeds and
// issues none.
func TestEndedQueueMaintenanceReportIssuesNoBarrier(t *testing.T) {
	store, op, _, queue := endedMaintenanceFixture(t)
	native := nativefixture.Observation{Boot: "inspection-boot"}
	refusal := &refuseEveryBarrier{}
	store.SetFaultInjector(refusal)
	err := ObserveMaintenanceContext(t.Context(), store, op.request.IdentityID(), queue, native, taskdir.ObserveControlReads, func(observed MaintenanceObservation) error {
		if !observed.SettlementEligible {
			t.Error("ended-queue report lost settlement eligibility")
		}
		return nil
	})
	store.SetFaultInjector(nil)
	if err != nil || refusal.count != 0 {
		t.Fatalf("ended-queue maintenance report = %v with %d barriers, want none", err, refusal.count)
	}
}

// Preparation is read-only: through a report handle it proves nothing and
// changes nothing, also over an ended queue row.
func TestReportHandlePreparesSettlementWithoutBarriers(t *testing.T) {
	store, op, pin, queue := endedMaintenanceFixture(t)
	native := nativefixture.Observation{Boot: "inspection-boot"}
	report, err := LoadOperationReportContext(t.Context(), store, op.request.IdentityID())
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, report.Close()) })
	before := journaltest.Snapshot(t, store.Root)
	refusal := &refuseEveryBarrier{}
	store.SetFaultInjector(refusal)
	_, challenge, err := report.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, native)
	store.SetFaultInjector(nil)
	if err != nil || challenge == "" || refusal.count != 0 {
		t.Fatalf("report preparation = challenge %q, %v with %d barriers; want a challenge and none", challenge, err, refusal.count)
	}
	if after := journaltest.Snapshot(t, store.Root); !maps.Equal(before, after) {
		t.Fatal("report preparation changed the journal")
	}
}

// An acting settlement read returns nothing it could not prove: preparation,
// confirmation over a saved winner and the disposition reader each report
// uncertain durability with no subject, challenge or winner, and succeed
// once the proof recovers.
func TestActingSettlementReturnsNothingBesideAFailedProof(t *testing.T) {
	store, op, pin, queue := endedMaintenanceFixture(t)
	native := nativefixture.Observation{Boot: "inspection-boot"}
	dir := filepath.Join(store.Root, "inspections", op.request.IdentityID())
	_, challenge, err := op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, native)
	opfixture.Must(t, err)

	var subject settlementrecord.MaintenanceDispositionSubject
	var prepared string
	prepare := func() (prepareErr error) {
		subject, prepared, prepareErr = op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, native)
		return prepareErr
	}
	if _, err = journaltest.WithBarriers(t, store, dir, prepare); !errors.Is(err, prooferr.ErrUncertainDurability) || subject != (settlementrecord.MaintenanceDispositionSubject{}) || prepared != "" {
		t.Fatalf("preparation over a failed proof = %+v %q, %v; want uncertain durability and nothing prepared", subject, prepared, err)
	}
	if _, err = journaltest.WithBarriers(t, store, "", prepare); err != nil || prepared != challenge {
		t.Fatalf("preparation after the proof recovered = %q, %v", prepared, err)
	}

	saved, err := op.ConfirmMaintenanceDispositionContext(t.Context(), pin, queue, challenge, native)
	opfixture.Must(t, err)
	assertWinnerOnlyBehindProof(t, store, dir, "confirmation", *saved, func() (*settlementrecord.MaintenanceDispositionRecord, error) {
		return op.ConfirmMaintenanceDispositionContext(t.Context(), pin, queue, challenge, native)
	})
	assertWinnerOnlyBehindProof(t, store, dir, "disposition read", *saved, func() (*settlementrecord.MaintenanceDispositionRecord, error) {
		return op.ReadMaintenanceDispositionContext(t.Context(), pin)
	})
}

// assertWinnerOnlyBehindProof runs an acting winner read once with the proof
// of dir failing, which must return uncertain durability and no winner, and
// once with the proof recovered, which must return the saved winner.
func assertWinnerOnlyBehindProof(t *testing.T, store *taskdir.Store, dir, name string, saved settlementrecord.MaintenanceDispositionRecord, read func() (*settlementrecord.MaintenanceDispositionRecord, error)) {
	t.Helper()
	var winner *settlementrecord.MaintenanceDispositionRecord
	run := func() (readErr error) {
		winner, readErr = read()
		return readErr
	}
	if _, err := journaltest.WithBarriers(t, store, dir, run); !errors.Is(err, prooferr.ErrUncertainDurability) || winner != nil {
		t.Fatalf("%s over a failed proof = %v, %v; want uncertain durability and no winner", name, winner, err)
	}
	if _, err := journaltest.WithBarriers(t, store, "", run); err != nil || winner == nil || *winner != saved {
		t.Fatalf("%s after the proof recovered = %v, %v; want the saved winner", name, winner, err)
	}
}

// contendedReceiptNative holds the journal's operation lock from the moment
// the report asks whether the worker is gone, which falls between its state
// read and its queue check, and keeps it until the test releases it.
type contendedReceiptNative struct {
	nativefixture.Observation
	hold func()
}

func (n contendedReceiptNative) ProcessAbsent(pid int, start string) (bool, error) {
	n.hold()
	return n.Observation.ProcessAbsent(pid, start)
}

// The report's receipt read never waits: with the journal held by another
// transaction it returns busy at once instead of waiting out its deadline.
func TestEndedQueueMaintenanceReportDoesNotWaitForTheReceipt(t *testing.T) {
	store, op, _, queue := endedMaintenanceFixture(t)
	holder, err := store.OpenInspection(op.request.IdentityID(), false)
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, holder.Close()) })
	held, release, finished := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	var once sync.Once
	hold := func() {
		once.Do(func() {
			go func() {
				finished <- holder.WithLock(context.Background(), func(*taskdir.ControlTransaction) error {
					close(held)
					<-release
					return nil
				})
			}()
			<-held
		})
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	started := time.Now()
	err = ObserveMaintenanceContext(ctx, store, op.request.IdentityID(), queue, contendedReceiptNative{Observation: nativefixture.Observation{Boot: "inspection-boot"}, hold: hold}, taskdir.ObserveControlReads, func(MaintenanceObservation) error { return nil })
	elapsed := time.Since(started)
	close(release)
	opfixture.Must(t, <-finished)
	if !errors.Is(err, task.ErrLockBusy) || elapsed > 10*time.Second {
		t.Fatalf("report over a held receipt = %v after %s, want an immediate busy", err, elapsed)
	}
}

// A fresh confirmation's committing transaction proves the winner it read
// back last. When only that final proof fails, no winner is returned; the
// retry finds and proves the same winner.
func TestFreshSettlementReturnsNoWinnerBesideAFailedFinalProof(t *testing.T) {
	barriersOfConfirmation := func() int {
		store, op, pin, queue := endedMaintenanceFixture(t)
		native := nativefixture.Observation{Boot: "inspection-boot"}
		_, challenge, err := op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, native)
		opfixture.Must(t, err)
		dir := filepath.Join(store.Root, "inspections", op.request.IdentityID())
		barriers, err := journaltest.WithBarriers(t, store, "", func() error {
			_, confirmErr := op.ConfirmMaintenanceDispositionContext(t.Context(), pin, queue, challenge, native)
			return confirmErr
		})
		opfixture.Must(t, err)
		return barriers.Count(dir)
	}
	final := barriersOfConfirmation()
	store, op, pin, queue := endedMaintenanceFixture(t)
	native := nativefixture.Observation{Boot: "inspection-boot"}
	_, challenge, err := op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, native)
	opfixture.Must(t, err)
	dir := filepath.Join(store.Root, "inspections", op.request.IdentityID())
	var winner *settlementrecord.MaintenanceDispositionRecord
	confirm := func() (confirmErr error) {
		winner, confirmErr = op.ConfirmMaintenanceDispositionContext(t.Context(), pin, queue, challenge, native)
		return confirmErr
	}
	if _, err = journaltest.WithInjectedBarriers(t, store, &journaltest.Barriers{FailDir: dir, FailAfter: final - 1}, confirm); !errors.Is(err, prooferr.ErrUncertainDurability) || winner != nil {
		t.Fatalf("confirmation whose final proof failed = %v, %v; want uncertain durability and no winner", winner, err)
	}
	if _, err = journaltest.WithBarriers(t, store, "", confirm); err != nil || winner == nil || winner.Challenge != challenge {
		t.Fatalf("confirmation after the proof recovered = %v, %v; want the committed winner", winner, err)
	}
}
