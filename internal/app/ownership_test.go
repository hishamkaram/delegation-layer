package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/custody"
	custodyfixture "github.com/hishamkaram/delegation-layer/internal/app/custody/testsupport"
	wakefixture "github.com/hishamkaram/delegation-layer/internal/app/maintenancewake/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/app/queuecleanup"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/custodycase"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/priorfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootjournal"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootstop"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/settlementcase"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/turnfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

type custodyObservationCommand func(*taskdir.Store, string) commandResult

func custodyObservationCommands() map[string]custodyObservationCommand {
	return map[string]custodyObservationCommand{
		"status": func(store *taskdir.Store, taskID string) commandResult {
			return status(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: taskID}}, Dependencies{ResourceChecker: resourcecheck.Clear()})
		},
		"collect": func(store *taskdir.Store, taskID string) commandResult {
			return collect(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: taskID}}, storeDependencies{})
		},
	}
}

// custodyObservedResult is the observable command result a custody fault must
// never change.
func custodyObservedResult(t *testing.T, result commandResult) string {
	t.Helper()
	response, err := json.Marshal(result.response)
	if err != nil {
		t.Fatal(err)
	}
	errText := ""
	if result.err != nil {
		errText = result.err.Error()
	}
	encoded, err := json.Marshal(struct {
		Code     int
		Err      string
		Response json.RawMessage
	}{result.code, errText, response})
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// TestStatusAndCollectReleaseCustodyOnEveryClosedPath covers closures that
// Interrupted() does not report: a budget closure (timed out), a requested
// closure and a completed native closure. A missing pool retains its views and
// never changes the command result; the next observation releases the exact
// recorded pool.
func TestStatusAndCollectReleaseCustodyOnEveryClosedPath(t *testing.T) {
	t.Parallel()
	causes := []string{lifetimerecord.LifetimeTerminationBudget, lifetimerecord.LifetimeTerminationRequested, lifetimerecord.LifetimeTerminationCompleted}
	for name, run := range custodyObservationCommands() {
		for _, cause := range causes {
			t.Run(name+"/"+cause, func(t *testing.T) {
				store, td, request := lifecyclefixture.NewAppTestTask(t, false)
				defer lifecyclefixture.CloseAppTestTask(t, store, td)
				placement := custodyfixture.NewPlacement(t)
				registration := custodyfixture.RecordLifetime(t, td, placement, cause)
				custodyfixture.BindView(t, registration)

				restore := custodyfixture.MovePool(t, placement)
				faulted := custodyObservedResult(t, run(store, request.TaskID))
				restore()
				if !custodyfixture.Pending(t, registration) {
					t.Fatal("a missing pool was treated as released")
				}
				healthy := custodyObservedResult(t, run(store, request.TaskID))
				if faulted != healthy {
					t.Fatalf("custody fault changed the result:\nfaulted %s\nhealthy %s", faulted, healthy)
				}
				if custodyfixture.Pending(t, registration) {
					t.Fatalf("%s did not release custody after a %s closure", name, cause)
				}
			})
		}
	}
}

func TestStatusAndCollectKeepCustodyWhileClosurePending(t *testing.T) {
	for name, run := range custodyObservationCommands() {
		t.Run(name, func(t *testing.T) {
			store, td, request := lifecyclefixture.NewAppTestTask(t, false)
			defer lifecyclefixture.CloseAppTestTask(t, store, td)
			registration := custodyfixture.RecordLifetime(t, td, custodyfixture.NewPlacement(t), custodyfixture.LifetimeOpen)
			custodyfixture.BindView(t, registration)
			run(store, request.TaskID)
			if !custodyfixture.Pending(t, registration) {
				t.Fatalf("%s released custody before canonical closure", name)
			}
		})
	}
}

func TestCollectReleasesCustodyBesideTerminalOutcome(t *testing.T) {
	store, td, req := priorfixture.New(t, false, testPriorSession())
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	if err := td.ClaimSession(req.Provider, req.PriorSession.ConversationID); err != nil {
		t.Fatal(err)
	}
	turnfixture.SealRejected(t, td)
	registration := custodyfixture.RecordLifetime(t, td, custodyfixture.NewPlacement(t), lifetimerecord.LifetimeTerminationBudget)
	custodyfixture.BindView(t, registration)
	collected := collect(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: req.TaskID}}, storeDependencies{})
	if collected.response.Publication != task.PublicationRejected.String() || collected.code != 4 {
		t.Fatalf("collect = code %d err=%v %+v, want the rejected outcome", collected.code, collected.err, collected.response)
	}
	if custodyfixture.Pending(t, registration) {
		t.Fatal("collect of a terminal task did not release custody")
	}
}

func TestLifetimeCustodyResolverIgnoresUnplacedRegistrations(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	if err := custody.Release(t.Context(), td, nil); err != nil {
		t.Fatalf("release without registration: %v", err)
	}
	custodyfixture.RecordLifetime(t, td, nil, lifetimerecord.LifetimeTerminationBudget)
	if err := custody.Release(t.Context(), td, nil); err != nil {
		t.Fatalf("release of a legacy registration: %v", err)
	}
	if pending, err := custody.PendingForRemoval(t.Context(), td); err != nil || pending {
		t.Fatalf("legacy registration pending = %t, %v; want nothing to release", pending, err)
	}
}

func TestLifetimeCustodyResolverRetainsMissingPool(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	placement := custodyfixture.NewPlacement(t)
	registration := custodyfixture.RecordLifetime(t, td, placement, lifetimerecord.LifetimeTerminationCompleted)
	custodyfixture.BindView(t, registration)

	restore := custodyfixture.MovePool(t, placement)
	if err := custody.Release(t.Context(), td, nil); err == nil {
		t.Fatal("release of a missing pool reported success")
	}
	if _, err := custody.PendingForRemoval(t.Context(), td); err == nil {
		t.Fatal("pending check of a missing pool reported an answer")
	}
	restore()
	if pending, err := custody.PendingForRemoval(t.Context(), td); err != nil || !pending {
		t.Fatalf("restored pool pending = %t, %v; want retained views", pending, err)
	}
	if err := custody.Release(t.Context(), td, nil); err != nil {
		t.Fatal(err)
	}
	if pending, err := custody.PendingForRemoval(t.Context(), td); err != nil || pending {
		t.Fatalf("released pool pending = %t, %v", pending, err)
	}
	if err := custody.Release(t.Context(), td, nil); err != nil {
		t.Fatalf("a second release of the same owner: %v", err)
	}
}

// newCustodyRebootFixture is the canonical budget-closure command fixture with
// the lifetime recorded here instead, so its registration carries placement.
func newCustodyRebootFixture(t *testing.T, holdRunnerLease bool, cause string) (*rebootFixture, *lifetimerecord.LifetimeRegistrationRecord) {
	t.Helper()
	setup := budgetClosureSetup()
	setup.Stage, setup.HoldRunnerLease = rebootjournal.None, holdRunnerLease
	fixture := newRebootFixture(t, setup)
	registration := custodyfixture.RecordLifetime(t, fixture.td, custodyfixture.NewPlacement(t), cause)
	rebootstop.Request(t, fixture.td, budgetClosureStopID, "budget")
	custodyfixture.BindView(t, registration)
	return fixture, registration
}

// TestStatusAndCollectRequestCustodyReleaseWhenOfferDerivationFails: a
// malformed provider identity makes the timed-out offer's session resolution
// fail after closure is proven. The offer is absent and the session fault is
// reported. The private public path releases nothing: a pool fault is only a
// warning, a provable remaining release persists one full wake, and the
// elected owner's custody phase then releases the exact recorded pool without
// changing that result.
func TestStatusAndCollectRequestCustodyReleaseWhenOfferDerivationFails(t *testing.T) {
	t.Parallel()
	commands := map[string]func(*testing.T, *rebootFixture) commandResult{"status": rebootStatus, "collect": rebootCollect}
	for name, run := range commands {
		t.Run(name, func(t *testing.T) {
			fixture, registration := newCustodyRebootFixture(t, false, lifetimerecord.LifetimeTerminationBudget)
			requireBudgetClosureLifetime(t, fixture.td, lifetimerecord.LifetimeTerminationBudget)
			testfile.Write(t, filepath.Join(fixture.td.Dir, "provider.ref.json"), []byte("{"))

			restore := custodyfixture.MovePool(t, registration.CustodyPlacement)
			before := wakefixture.Read(t, fixture.root)
			faultedResult := run(t, fixture)
			restore()
			if !custodyfixture.Pending(t, registration) {
				t.Fatal("a missing pool was treated as released")
			}
			wakefixture.RequireUnchanged(t, fixture.root, before, "a pool fault")
			healthyResult := run(t, fixture)
			custodycase.RequirePublicRequest(t, fixture.root, registration, before)
			custodycase.RunOwner(t, fixture.root)
			for _, result := range []commandResult{faultedResult, healthyResult} {
				if result.response.Continuation != nil || result.err == nil || !strings.Contains(result.err.Error(), "predecessor session is unavailable") {
					t.Fatalf("%s with failed offer derivation = code %d err=%v continuation=%+v", name, result.code, result.err, result.response.Continuation)
				}
			}
			if faulted, healthy := custodyObservedResult(t, faultedResult), custodyObservedResult(t, healthyResult); faulted != healthy {
				t.Fatalf("custody fault changed the result:\nfaulted %s\nhealthy %s", faulted, healthy)
			}
			if custodyfixture.Pending(t, registration) {
				t.Fatalf("the owner did not release custody after %s requested it", name)
			}
			settled := wakefixture.Read(t, fixture.root)
			run(t, fixture)
			wakefixture.RequireUnchanged(t, fixture.root, settled, "a settled "+name+" poll")
		})
	}
}

// TestStatusRequestsClosedCustodyReleaseWhileRunnerLeaseIsHeld: the runner
// lease (not the lifetime-owner lease) is still held, so no resumable
// continuation is offered, but canonical closure alone makes release work
// remain. The public path persists a wake and the owner releases; an open
// lifetime keeps its views and requests nothing. Each command runs alone on a
// fresh fixture, so one command's request can never mask another's.
func TestStatusRequestsClosedCustodyReleaseWhileRunnerLeaseIsHeld(t *testing.T) {
	// Only status derives the held-lease offer; collect alone reports none.
	commands := map[string]struct {
		run           func(*testing.T, *rebootFixture) commandResult
		reportsLeased bool
	}{"status": {rebootStatus, true}, "collect": {rebootCollect, false}}
	for name, command := range commands {
		for _, tc := range []struct {
			cause       string
			wantPending bool
		}{
			{cause: lifetimerecord.LifetimeTerminationBudget, wantPending: false},
			{cause: custodyfixture.LifetimeOpen, wantPending: true},
		} {
			t.Run(name+"/closed="+strconv.FormatBool(!tc.wantPending), func(t *testing.T) {
				fixture, registration := newCustodyRebootFixture(t, true, tc.cause)
				requireRunnerLeaseHeld(t, fixture)
				before := wakefixture.Read(t, fixture.root)
				requireRunnerLeaseHeldOffer(t, command.run(t, fixture), command.reportsLeased && !tc.wantPending)
				if tc.wantPending {
					wakefixture.RequireUnchanged(t, fixture.root, before, "an open lifetime")
				} else {
					custodycase.RequirePublicRequest(t, fixture.root, registration, before)
				}
				custodycase.RunOwner(t, fixture.root)
				if got := custodyfixture.Pending(t, registration); got != tc.wantPending {
					t.Fatalf("%s left custody pending = %t, want %t", name, got, tc.wantPending)
				}
			})
		}
	}
}

// requireRunnerLeaseHeld observes the fixture's runner lease through a second
// task handle, as an independent observer would.
func requireRunnerLeaseHeld(t *testing.T, fixture *rebootFixture) {
	t.Helper()
	observer, err := fixture.store.OpenTask(fixture.req.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	released, err := observer.RunnerLeaseReleased()
	if closeErr := observer.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil || released {
		t.Fatalf("runner lease released=%t err=%v, want held", released, err)
	}
}

// requireRunnerLeaseHeldOffer requires that no observation offers a resumable
// continuation while the runner lease is held and, when reported is set, that
// the offer names the held lease.
func requireRunnerLeaseHeldOffer(t *testing.T, result commandResult, reported bool) {
	t.Helper()
	offer := result.response.Continuation
	if offer != nil && offer.Resumable {
		t.Fatalf("%s offered a resumable continuation while the runner lease is held: %+v", result.response.Command, offer)
	}
	if reported && (offer == nil || offer.Reason != "runner lease is still active") {
		t.Fatalf("%s continuation %+v, want the held runner lease reported", result.response.Command, offer)
	}
}

func TestOperatorDispositionDoesNotReleaseCustody(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	settlementcase.PrepareAdmission(t, td)
	placement := custodyfixture.NewPlacement(t)
	settlementcase.RecordLifetime(t, td, placement)
	registration, err := td.ReadLifetimeRegistrationContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	custodyfixture.BindView(t, registration)
	settlementcase.Confirm(t, td)
	if err = custody.Release(t.Context(), td, func(error) {}); err != nil {
		t.Fatal(err)
	}
	if !custodyfixture.Pending(t, registration) {
		t.Fatal("maintenance permission released executable custody")
	}
	closed, err := store.ReadTaskExecutionClosureContext(t.Context(), td.TaskID)
	if err != nil || closed.Proof != nil {
		t.Fatalf("resource closure became available: %+v %v", closed, err)
	}
}

// TestFullCustodyPassReleasesClosedTasksConcurrentlyOverSharedStore composes
// the elected owner's full custody phase over one shared store, the canonical
// guardian closure proof and real pools. Five closed tasks share one pool with
// an open lifetime, one closed task has its own pool, and two closed tasks
// interleaved in the inventory have missing pools; an unplaced task and a
// partially created directory hold nothing. One pass releases every closed
// task whose pool is present, keeps the open lifetime's custody in the shared
// pool, reports both missing pools in inventory order without skipping a
// sibling, and closes every task handle and pool descriptor it opened. Once the
// pools are back, the next pass releases them and still keeps the open one.
func TestFullCustodyPassReleasesClosedTasksConcurrentlyOverSharedStore(t *testing.T) {
	store, unplaced, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, unplaced)
	shared := custodyfixture.NewPlacement(t)
	var closed []*lifetimerecord.LifetimeRegistrationRecord
	for _, digit := range []string{"2", "4", "5", "7", "9"} {
		closed = append(closed, custodyfixture.NewTaskInPool(t, store, custodyfixture.TaskID(digit), shared, lifetimerecord.LifetimeTerminationCompleted))
	}
	closed = append(closed, custodyfixture.NewTaskInPool(t, store, custodyfixture.TaskID("a"), custodyfixture.NewPlacement(t), lifetimerecord.LifetimeTerminationBudget))
	open := custodyfixture.NewTaskInPool(t, store, custodyfixture.TaskID("6"), shared, custodyfixture.LifetimeOpen)
	missing := []*lifetimerecord.LifetimeRegistrationRecord{
		custodyfixture.NewTaskInPool(t, store, custodyfixture.TaskID("3"), custodyfixture.NewPlacement(t), lifetimerecord.LifetimeTerminationCompleted),
		custodyfixture.NewTaskInPool(t, store, custodyfixture.TaskID("8"), custodyfixture.NewPlacement(t), lifetimerecord.LifetimeTerminationBudget),
	}
	if err := os.Mkdir(filepath.Join(store.Root, "tasks", custodyfixture.TaskID("1")), 0o700); err != nil {
		t.Fatal(err)
	}
	var restores []func()
	for _, registration := range missing {
		restores = append(restores, custodyfixture.MovePool(t, registration.CustodyPlacement))
	}

	descriptors := custodyfixture.OpenDescriptorCount(t)
	err := queuecleanup.ReleaseCustody(t.Context(), store.Root, supervisorref.SupervisorRef{}, pueue.PrivateTerminalCustodyScope{Full: true})
	if after := custodyfixture.OpenDescriptorCount(t); after != descriptors {
		t.Fatalf("the pass left %d descriptors open, want %d", after, descriptors)
	}
	for _, restore := range restores {
		restore()
	}
	first, second := strings.Index(fmt.Sprint(err), missing[0].TaskID), strings.Index(fmt.Sprint(err), missing[1].TaskID)
	if first < 0 || second < first {
		t.Fatalf("full custody fault = %v, want both missing pools' tasks in inventory order", err)
	}
	for _, registration := range closed {
		if custodyfixture.Pending(t, registration) {
			t.Fatalf("closed task %s kept custody beside an independent pool fault", registration.TaskID)
		}
	}
	for _, registration := range append([]*lifetimerecord.LifetimeRegistrationRecord{open}, missing...) {
		if !custodyfixture.Pending(t, registration) {
			t.Fatalf("task %s released custody from an open lifetime or a missing pool", registration.TaskID)
		}
	}

	custodycase.RunOwner(t, store.Root)
	if custodyfixture.Pending(t, missing[0]) || custodyfixture.Pending(t, missing[1]) || !custodyfixture.Pending(t, open) {
		t.Fatal("the next full pass did not release only the restored closed pools")
	}
}
