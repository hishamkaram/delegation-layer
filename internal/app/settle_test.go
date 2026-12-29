package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/queuewindow"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/responseclock"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/settlementcase"

	waitpoll "github.com/hishamkaram/delegation-layer/internal/app/taskwait/watch"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskids"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/savedqueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	supervisorfixturestore "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/store"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"

	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalpair"

	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	"golang.org/x/sys/unix"

	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/app/taskwait"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdisposition "github.com/hishamkaram/delegation-layer/internal/task/disposition"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

func TestSettlementPublicConsumersStopWithoutReadyOrNativeClosure(t *testing.T) {
	store, td := settlementcase.Observed(t)
	commands := map[string]func() commandResult{
		"status": func() commandResult {
			return status(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: td.TaskID}}, Dependencies{ReportDiagnostic: func(error) {}})
		},
		"collect": func() commandResult {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			return collectContext(ctx, Arguments{Values: commandinput.Values{Root: store.Root, TaskID: td.TaskID, Watch: time.Hour}}, storeDependencies{reportDiagnostic: func(error) {}})
		},
		"wait": func() commandResult {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			return waitTasksContext(ctx, Arguments{Values: commandinput.Values{Root: store.Root, WaitOptions: commandinput.WaitOptions{WaitTaskIDs: []string{td.TaskID}}, Watch: time.Hour}}, storeDependencies{})
		},
	}
	for name, run := range commands {
		t.Run(name, func(t *testing.T) {
			assertAdministrativeSettlementObservation(t, name, responseclock.Run(t, run))
		})
	}
	evidence, err := lifetimeread.LoadEvidence(t.Context(), td)
	settlementcase.Require(t, err)
	closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
	if err != nil || closure.Closed() {
		t.Fatalf("closure=%+v err=%v", closure, err)
	}
	if _, err = os.Stat(filepath.Join(td.Dir, "provider.started.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("observation replayed provider")
	}
}

func TestSettlementCLIReadOnlyPrepareAndExplicitConfirm(t *testing.T) {
	fixture := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
	historicalqueue.Ended(t, fixture.statusPath, fixture.req, fixture.receipt.NumericTaskID)
	settlementcase.RecordLifetime(t, fixture.td, nil)
	deps := fixture.dependencies()
	probe := filepath.Join(fixture.root, ".probe")
	if err := os.Remove(probe); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(probe, []byte("write support forbidden"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := supervisorfixturestore.SnapshotStore(t, fixture.root)
	a := Arguments{Values: commandinput.Values{Root: fixture.root, TaskID: fixture.td.TaskID, SettlementOptions: commandinput.SettlementOptions{SettlementPrepare: true}}}
	prepared := settleContext(t.Context(), a, deps)
	if prepared.code != 0 || prepared.response.Settlement == nil || prepared.response.Settlement.AdministrativeState != "prepared" {
		t.Fatalf("read-only prepare: %+v", prepared)
	}
	if !reflect.DeepEqual(before, supervisorfixturestore.SnapshotStore(t, fixture.root)) {
		t.Fatal("prepare modified storage or ran a filesystem probe")
	}
	a.SettlementPrepare = false
	a.SettlementConfirm = prepared.response.Settlement.Challenge
	blocked := settleContext(t.Context(), a, deps)
	if blocked.code != 1 {
		t.Fatalf("confirm bypassed normal durability support: %+v", blocked)
	}
	if err := os.Remove(probe); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(probe, 0o700); err != nil {
		t.Fatal(err)
	}
	confirmed := settleContext(t.Context(), a, deps)
	if confirmed.code != 0 || confirmed.response.Settlement == nil || confirmed.response.Settlement.AdministrativeState != "settled" {
		t.Fatalf("explicit confirmation: %+v", confirmed)
	}
	again := settleContext(t.Context(), a, deps)
	if again.code != 0 || !reflect.DeepEqual(confirmed.response.Settlement, again.response.Settlement) {
		t.Fatalf("confirmation retry changed winner: %+v", again)
	}
}

func TestSettlementLateRealOutcomeAndMalformedAdministrativeHistoryPrecedence(t *testing.T) {
	for _, verdict := range []string{task.VerdictCommitted, task.VerdictRejected} {
		t.Run(verdict, func(t *testing.T) {
			store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
			meta := settlementcase.PrepareAdmission(t, td)
			settlementcase.RecordLifetime(t, td, nil)
			settlementcase.Confirm(t, td)
			before, err := os.ReadFile(filepath.Join(td.Dir, "operator-disposition.json"))
			settlementcase.Require(t, err)
			// Late finalization uses the normal runner/store owner without a provider process.
			permit, err := td.PrepareStart(0)
			settlementcase.Require(t, err)
			settlementcase.Require(t, permit.Consume())
			settlementcase.Require(t, td.RecordStarted(0))
			settlementcase.Require(t, td.WriteRawFiles("late real answer\n", ""))
			if _, err = td.Seal(exitrecord.InvocationStarted, 0, "", meta.Predicate); err != nil {
				t.Fatal(err)
			}
			settlementcase.Require(t, permit.Release())
			name := "result.txt"
			if verdict == task.VerdictRejected {
				name = "publish.reject"
			}
			outcome, cleanupErr, publishErr := td.PublishCandidateForTest(verdict, name, []byte("late real answer\n"), meta.Predicate)
			if err = errors.Join(cleanupErr, publishErr); err != nil || outcome == nil {
				t.Fatalf("late native evidence: %v", err)
			}
			for _, malformed := range []bool{false, true} {
				assertLateSettlementOutcome(t, store, td, verdict, malformed)
			}
			settlementcase.Require(t, os.WriteFile(filepath.Join(td.Dir, "operator-disposition.json"), before, 0o600))
		})
	}
}

func TestSettlementHistoricalDrainControlRefusesReusedNumericWrongLabel(t *testing.T) {
	fixture := prepareObservationPhasePublishedInstallation(t)
	current, found, err := bindingrecord.Read(fixture.root)
	if err != nil || !found || current == fixture.predecessor {
		t.Fatalf("fixture did not install a different generation: %+v %v", current, err)
	}
	savedqueue.Write(t, fixture.statusPath, "delegate:"+fixture.store.RootID+":"+strings.Repeat("9", 32), queueprotocol.StateQueued)
	pin, err := fixture.store.PinRootContext(t.Context())
	settlementcase.Require(t, err)
	var client *pueue.Client
	err = pueue.WithExistingBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		if _, beginErr := pueue.BeginPrivateUpgradeWithLock(ctx, pin, upgradestate.UpgradeOperationRequired, fixture.options); beginErr != nil {
			return beginErr
		}
		var probeErr error
		client, probeErr = pueue.ProbeSavedPrivateMaintenanceWithLock(ctx, fixture.root, fixture.predecessor, fixture.options, func(context.Context) (string, string, error) { return fixture.clientB, fixture.daemonB, nil })
		return probeErr
	})
	if err != nil || client == nil {
		t.Fatalf("connected historical control never reached exact row gate: %v", err)
	}
	defer func() {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	permit, err := fixture.td.PrepareStop(strings.Repeat("8", 32), "user", time.Time{})
	settlementcase.Require(t, err)
	defer func() {
		if closeErr := permit.Release(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	testfile.Write(t, fixture.commandLog, nil)
	result, err := client.Stop(t.Context(), permit)
	if !errors.Is(err, queueprotocol.ErrUnknown) || result.Matched || result.Attempted {
		t.Fatalf("retired task addressed reused numeric row: %+v %v", result, err)
	}
	assertNoSettlementControlMutation(t, observePhaseStatusCommands(fixture)())
}

func assertLateSettlementOutcome(t *testing.T, store *taskdir.Store, td *taskdir.TaskDir, verdict string, malformed bool) {
	t.Helper()

	if malformed {
		settlementcase.Require(t, os.WriteFile(filepath.Join(td.Dir, "operator-disposition.json"), []byte("{malformed"), 0o600))
	}
	result := collect(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: td.TaskID}}, storeDependencies{reportDiagnostic: func(error) {}})
	want := 0
	if verdict == task.VerdictRejected {
		want = 4
	}
	if result.code != want || result.response.Outcome == nil || result.response.Settlement != nil {
		t.Fatalf("outcome lost precedence malformed=%t: %+v", malformed, result)
	}
	reader, readErr := taskdir.OpenReadOnlyStoreContext(t.Context(), store.Root, nativecatalog.Predicates())
	settlementcase.Require(t, readErr)
	facts, readErr := reader.ReadTaskEvidence(t.Context(), td.TaskID)
	settlementcase.Require(t, reader.Close())
	if readErr != nil || facts.OperatorDisposition != nil || facts.Inspection.Outcome == nil {
		t.Fatalf("read-only outcome hidden: %+v %v", facts, readErr)
	}
}

func TestSettlementGhostStatusStopsExistingLifetimePending(t *testing.T) {
	fixture := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
	historicalqueue.Ended(t, fixture.statusPath, fixture.req, fixture.receipt.NumericTaskID)
	settlementcase.RecordLifetime(t, fixture.td, nil)
	settlementcase.Confirm(t, fixture.td)
	result := status(Arguments{Values: commandinput.Values{Root: fixture.root, TaskID: fixture.td.TaskID}}, fixture.dependencies())
	if result.code != 0 || result.response.Pending != nil || result.response.Settlement == nil || result.response.Failure == nil || result.response.Failure.Code != "administrative_settlement" {
		t.Fatalf("ended cooperative ghost stayed in lifetime polling: %+v", result)
	}
}

func assertAdministrativeSettlementObservation(t *testing.T, name string, result commandResult) {
	t.Helper()
	expected := 1
	if name == "status" {
		expected = 0
	}
	if result.code != expected || result.response.Failure == nil || result.response.Failure.Code != "administrative_settlement" || result.response.Failure.NextAction != "stop_and_report" {
		t.Fatalf("settlement did not stop public observation: %+v", result)
	}
	if result.response.Publication != "unknown" || result.response.Liveness == "ended" || result.response.Outcome != nil || result.response.Continuation != nil {
		t.Fatalf("administrative permission became native or publication authority: %+v", result.response)
	}
	if name == "wait" && (result.response.Wait.Satisfied || result.response.Wait.Tasks[0].Ready || result.response.Wait.Tasks[0].Settlement == nil) {
		t.Fatal("settlement satisfied wait readiness")
	}
}

func assertNoSettlementControlMutation(t *testing.T, commands [][]string) {
	t.Helper()
	for _, argv := range commands {
		for _, arg := range argv {
			if arg == "remove" || arg == "kill" {
				t.Fatalf("wrong-label row mutated: %q", argv)
			}
		}
	}
}

func TestSettlementMixedCommittedWaitPreservesAnyAllContract(t *testing.T) {
	store, settled := settlementcase.Observed(t)
	committed, _ := lifecyclefixture.NewAppTaskInStore(t, store, taskids.First, true, nil)
	winner, cleanupErr, collectErr := committed.Collect(predicateref.FixturePredicateRef())
	settlementcase.Require(t, errors.Join(cleanupErr, collectErr))
	if winner == nil || winner.Verdict != task.VerdictCommitted {
		t.Fatal("fixture did not publish a genuine committed outcome")
	}
	for _, test := range []struct {
		name      string
		ids       []string
		all       bool
		code      int
		satisfied bool
	}{
		{"any settled first", []string{settled.TaskID, committed.TaskID}, false, 0, true},
		{"any committed first", []string{committed.TaskID, settled.TaskID}, false, 0, true},
		{"all settled first", []string{settled.TaskID, committed.TaskID}, true, 1, false},
		{"all committed first", []string{committed.TaskID, settled.TaskID}, true, 1, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := waitTasks(Arguments{Values: commandinput.Values{Root: store.Root, WaitOptions: commandinput.WaitOptions{WaitTaskIDs: test.ids, WaitAll: test.all}}}, storeDependencies{})
			if result.code != test.code || result.response.Wait == nil || result.response.Wait.Satisfied != test.satisfied {
				t.Fatalf("mixed wait changed mode semantics: %+v", result)
			}
			assertMixedSettlementWaitSummaries(t, result.response.Wait, test.ids, settled.TaskID)
			if test.satisfied {
				if result.response.Failure != nil {
					t.Fatalf("satisfied any-of inherited an unrelated task failure: %+v", result.response.Failure)
				}
			} else if result.response.Failure == nil || result.response.Failure.Code != "administrative_settlement" || result.response.Failure.NextAction != "stop_and_report" {
				t.Fatalf("unmet all-of lost settlement stop guidance: %+v", result.response.Failure)
			}
		})
	}
}

func assertMixedSettlementWaitSummaries(t *testing.T, watch *taskwait.Report, ids []string, settledID string) {
	t.Helper()
	if len(watch.Tasks) != len(ids) {
		t.Fatalf("mixed wait dropped task summaries: %+v", watch.Tasks)
	}
	for index, id := range ids {
		item := watch.Tasks[index]
		if item.TaskID != id {
			t.Fatalf("mixed wait changed requested task order: %+v", watch.Tasks)
		}
		assertMixedSettlementWaitTask(t, item, id == settledID)
	}
}

func assertMixedSettlementWaitTask(t *testing.T, item taskwait.Item, settled bool) {
	t.Helper()
	if settled {
		if item.Ready || item.Settlement == nil || item.Publication != "unknown" {
			t.Fatalf("settled task became genuine result readiness: %+v", item)
		}
		if item.Failure == nil || item.Failure.Code != "administrative_settlement" {
			t.Fatalf("settled task lost its own administrative summary: %+v", item)
		}
		return
	}
	if !item.Ready || item.Settlement != nil || item.Publication != "committed" {
		t.Fatalf("genuine committed task lost readiness: %+v", item)
	}
}

func TestSettlementMixedPendingWaitKeepsAnyUnsettledMember(t *testing.T) {
	store, settled := settlementcase.Observed(t)
	pending, _ := lifecyclefixture.NewAppTaskInStore(t, store, taskids.First, true, nil)
	for _, test := range []struct {
		name string
		ids  []string
		all  bool
		code int
	}{
		{"any settled first", []string{settled.TaskID, pending.TaskID}, false, 3},
		{"any pending first", []string{pending.TaskID, settled.TaskID}, false, 3},
		{"all settled first", []string{settled.TaskID, pending.TaskID}, true, 1},
		{"all pending first", []string{pending.TaskID, settled.TaskID}, true, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := waitTasks(Arguments{Values: commandinput.Values{Root: store.Root, WaitOptions: commandinput.WaitOptions{WaitTaskIDs: test.ids, WaitAll: test.all}}}, storeDependencies{})
			if result.code != test.code || result.response.Wait == nil || result.response.Wait.Satisfied {
				t.Fatalf("settlement stopped an eligible remaining member: code=%d wait=%+v error=%v", result.code, result.response.Wait, result.err)
			}
			assertPendingSettlementWaitSummaries(t, result.response.Wait, test.ids, settled.TaskID)
		})
	}
}

func assertPendingSettlementWaitSummaries(t *testing.T, watch *taskwait.Report, ids []string, settledID string) {
	t.Helper()
	if len(watch.Tasks) != len(ids) {
		t.Fatalf("mixed pending wait dropped summaries: %+v", watch.Tasks)
	}
	for index, id := range ids {
		item := watch.Tasks[index]
		if item.TaskID != id {
			t.Fatalf("mixed pending wait changed input order: %+v", watch.Tasks)
		}
		if id == settledID {
			assertMixedSettlementWaitTask(t, item, true)
			continue
		}
		if item.Ready || item.Settlement != nil || item.Publication != "pending" {
			t.Fatalf("unpublished sealed member lost its pending state: %+v", item)
		}
	}
}

func TestSettlementAllMembersSettledStopsAny(t *testing.T) {
	store, first := settlementcase.Observed(t)
	second, _ := lifecyclefixture.NewAppTaskInStore(t, store, taskids.First, false, nil)
	settlementcase.PrepareAdmission(t, second)
	settlementcase.RecordLifetime(t, second, nil)
	settlementcase.Confirm(t, second)
	result := waitTasks(Arguments{Values: commandinput.Values{Root: store.Root, WaitOptions: commandinput.WaitOptions{WaitTaskIDs: []string{first.TaskID, second.TaskID}}}}, storeDependencies{})
	if result.code != 1 || result.response.Wait == nil || result.response.Wait.Satisfied {
		t.Fatalf("all-settled any-of kept watching: %+v", result)
	}
	for _, item := range result.response.Wait.Tasks {
		assertMixedSettlementWaitTask(t, item, true)
	}
}

// These immutable snapshots come from the real rooted reader before and after
// canonical publication. The test owns only their delivery order, not Ready.
type settlementPublicationSnapshots struct {
	*taskdir.ReadOnlyStore
	pendingID string
	before    taskfacts.TaskEvidence
	after     taskfacts.TaskEvidence
	reads     int
}

func (r *settlementPublicationSnapshots) ReadTaskEvidence(ctx context.Context, id string) (taskfacts.TaskEvidence, error) {
	if err := ctx.Err(); err != nil {
		return taskfacts.TaskEvidence{TaskID: id}, err
	}
	if id != r.pendingID {
		return r.ReadOnlyStore.ReadTaskEvidence(ctx, id)
	}
	r.reads++
	if r.reads == 1 {
		return r.before, nil
	}
	return r.after, nil
}

func TestSettlementAnyFollowsCanonicalPendingPublication(t *testing.T) {
	store, settled := settlementcase.Observed(t)
	pending, _ := lifecyclefixture.NewAppTaskInStore(t, store, taskids.First, true, nil)
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), store.Root, nativecatalog.Predicates())
	settlementcase.Require(t, err)
	t.Cleanup(func() { settlementcase.Require(t, reader.Close()) })
	before, err := reader.ReadTaskEvidence(t.Context(), pending.TaskID)
	settlementcase.Require(t, err)
	if before.Inspection == nil || before.Inspection.Outcome != nil || before.Seal == nil {
		t.Fatal("fixture did not start with genuine pending sealed evidence")
	}
	winner, cleanupErr, collectErr := pending.Collect(predicateref.FixturePredicateRef())
	settlementcase.Require(t, errors.Join(cleanupErr, collectErr))
	if winner == nil || winner.Verdict != task.VerdictCommitted {
		t.Fatal("fixture did not canonically commit its pending outcome")
	}
	after, err := reader.ReadTaskEvidence(t.Context(), pending.TaskID)
	settlementcase.Require(t, err)
	snapshots := &settlementPublicationSnapshots{ReadOnlyStore: reader, pendingID: pending.TaskID, before: before, after: after}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	ids := []string{settled.TaskID, pending.TaskID}
	result := commandOutcome(waitpoll.Run(ctx, commandinput.Values{WaitOptions: commandinput.WaitOptions{WaitTaskIDs: ids}, Watch: 5 * time.Second}, snapshots, controlresponse.New("wait"), time.Nanosecond))
	if result.code != 0 || result.response.Wait == nil || !result.response.Wait.Satisfied || snapshots.reads < 2 {
		t.Fatalf("any-of stopped before real pending publication: code=%d reads=%d wait=%+v error=%v", result.code, snapshots.reads, result.response.Wait, result.err)
	}
	assertMixedSettlementWaitSummaries(t, result.response.Wait, ids, settled.TaskID)
}

func TestSettlementPendingObservationRetainsCommandAndLease(t *testing.T) {
	for _, confirm := range []bool{false, true} {
		name := "prepare"
		if confirm {
			name = "confirm"
		}
		t.Run(name, func(t *testing.T) {
			fixture, entered, release := prepareSettlementPendingFixture(t)
			receipt, err := fixture.td.ReadSupervisorReceipt()
			settlementcase.Require(t, err)
			queue := taskdisposition.OperatorDispositionQueue{NumericTaskID: receipt.NumericTaskID, Label: receipt.Label, Ended: true}
			_, challenge, err := fixture.td.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{})
			settlementcase.Require(t, err)
			args := Arguments{Values: commandinput.Values{Root: fixture.root, TaskID: fixture.td.TaskID, SettlementOptions: commandinput.SettlementOptions{SettlementPrepare: !confirm}}}
			if confirm {
				args.SettlementConfirm = challenge
			}
			deps := fixture.dependencies()
			// Setup clients join their work. The ordinary CLI transfers Pending.
			deps.SupervisorOptions.WaitForPendingClose = false
			deps.SupervisorOptions.ObservationTimeout = 2 * time.Second
			started := make(chan queueprotocol.CommandEvent, 1)
			deps.SupervisorOptions.Observer = func(event queueprotocol.CommandEvent) {
				if event.Stage == "started" && slices.Contains(event.Argv, "label="+receipt.Label) {
					started <- event
				}
			}
			call := startSettlementPendingCall(t, args, deps, release)
			awaitSettlementPendingGate(t, entered, call.done)
			ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
			defer cancel()
			var event queueprotocol.CommandEvent
			select {
			case event = <-started:
			case <-ctx.Done():
				t.Fatal("label query did not publish its native Start")
			}
			select {
			case <-call.done:
			case <-ctx.Done():
				t.Fatal("settlement did not return within the finite observation window while its label query remained owned")
			}
			pending := requireSettlementPendingResult(t, fixture, call.result, event)
			requireSettlementBootstrapLease(t, fixture.root, true)
			settlementcase.Require(t, release())
			joinSettlementPending(t, call.result.err)
			queuewindow.AssertResult(t, pending)
			requireSettlementBootstrapLease(t, fixture.root, false)
			requireNoPendingSettlementSidecar(t, fixture)
		})
	}
}

// Only the task-specific status blocks. The saved-private readiness probe and
// real store preparation finish before the native command enters this FIFO.
func prepareSettlementPendingFixture(t *testing.T) (*historicalSupervisorFixture, string, func() error) {
	t.Helper()
	fixture := newHistoricalSupervisorFixturePaths(t)
	workspace, _ := prepareHistoricalSupervisorExecutables(t, fixture)
	base := filepath.Dir(fixture.root)
	fifo, enabled, entered := filepath.Join(base, "label-release"), filepath.Join(base, "label-hold"), filepath.Join(base, "label-entered")
	settlementcase.Require(t, unix.Mkfifo(fifo, 0o600))
	gate, err := os.OpenFile(fifo, os.O_RDWR, 0)
	settlementcase.Require(t, err)
	release := sync.OnceValue(func() error {
		_, writeErr := gate.WriteString("release\n")
		return errors.Join(writeErr, gate.Close())
	})
	t.Cleanup(func() { settlementcase.Require(t, release()) })
	prefix := fmt.Sprintf(`#!/bin/sh
set -eu
if [ -f '%s' ]; then
  for argument in "$@"; do
    case "$argument" in
      label=*)
        printf 'started\n' > '%s'
        IFS= read -r release < '%s'
        break
        ;;
    esac
  done
fi
`, enabled, entered, fifo)
	pidPath := filepath.Join(fixture.root, ".supervisor", "run", "pueue.pid")
	execfixture.WriteExecutable(t, fixture.clientA, prefix+historicalpair.Client("A", fixture.readyPath, pidPath, fixture.statusPath, fixture.commandLog))
	fixture.options = historicalpair.Options()
	prepareHistoricalSupervisorTask(t, fixture, workspace)
	historicalqueue.Ended(t, fixture.statusPath, fixture.req, fixture.receipt.NumericTaskID)
	settlementcase.RecordLifetime(t, fixture.td, nil)
	settlementcase.Require(t, os.WriteFile(enabled, nil, 0o600))
	return fixture, entered, release
}

type settlementPendingCall struct {
	done   chan struct{}
	result commandResult
}

func startSettlementPendingCall(t *testing.T, args Arguments, deps Dependencies, release func() error) *settlementPendingCall {
	t.Helper()
	call := &settlementPendingCall{done: make(chan struct{})}
	t.Cleanup(func() {
		settlementcase.Require(t, release())
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), hanglimit.Duration)
		defer cancel()
		queuewindow.Wait(t, ctx, call.done, "settlement caller cleanup")
		joinSettlementPending(t, call.result.err)
	})
	go func() {
		call.result = settleContext(t.Context(), args, deps)
		close(call.done)
	}()
	return call
}

func awaitSettlementPendingGate(t *testing.T, entered string, done <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(entered); err == nil {
			return
		} else if !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		select {
		case <-done:
			t.Fatal("settlement returned before the exact label command entered its gate")
		case <-ctx.Done():
			t.Fatal("exact label command did not enter its gate")
		case <-ticker.C:
		}
	}
}

func requireSettlementPendingResult(t *testing.T, fixture *historicalSupervisorFixture, result commandResult, event queueprotocol.CommandEvent) *pueue.Pending {
	t.Helper()
	var inFlight *pueue.InFlightError
	if result.code != 1 || result.response.Settlement != nil || !errors.As(result.err, &inFlight) || inFlight.Pending == nil {
		t.Fatalf("settlement lost its owned pending query: %+v", result)
	}
	select {
	case <-inFlight.Pending.Done():
		t.Fatal("settlement completed the gated native command")
	default:
	}
	ref, err := processwatch.ObserveProcess(event.PID)
	settlementcase.Require(t, err)
	present, err := processwatch.ProcessPresent(ref)
	if err != nil || !present {
		t.Fatalf("pending command lost its native process: present=%t err=%v", present, err)
	}
	requireNoPendingSettlementSidecar(t, fixture)
	return inFlight.Pending
}

func requireNoPendingSettlementSidecar(t *testing.T, fixture *historicalSupervisorFixture) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(fixture.td.Dir, "operator-disposition.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("pending observation created a settlement sidecar: %v", err)
	}
}

func requireSettlementBootstrapLease(t *testing.T, root string, held bool) {
	t.Helper()
	timeout := 5 * time.Second
	if held {
		timeout = 100 * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	entered := false
	err := pueue.WithExistingBootstrapLockContext(ctx, root, func(context.Context) error {
		entered = true
		return nil
	})
	if held {
		if entered || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("pending command released bootstrap EX: entered=%t err=%v", entered, err)
		}
	} else if err != nil || !entered {
		t.Fatalf("joined command retained bootstrap EX: entered=%t err=%v", entered, err)
	}
}

func joinSettlementPending(t *testing.T, err error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), hanglimit.Duration)
	defer cancel()
	var inFlight *pueue.InFlightError
	if errors.As(err, &inFlight) && inFlight.Pending != nil {
		queuewindow.Wait(t, ctx, inFlight.Pending.Done(), "settlement command Wait")
	}
	var cleanup *pueue.BootstrapCleanupError
	if errors.As(err, &cleanup) {
		queuewindow.Wait(t, ctx, cleanup.Done(), "settlement bootstrap cleanup")
		if cleanupErr := cleanup.Close(); cleanupErr != nil {
			t.Errorf("settlement bootstrap cleanup: %v", cleanupErr)
		}
	}
}
