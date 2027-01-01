package guardianrun_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	admissionlifetimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/lifetimefixture"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/taskview"
	guardianrecovery "github.com/hishamkaram/delegation-layer/internal/guardian/recovery"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	"github.com/hishamkaram/delegation-layer/internal/guardian/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	stopfacts "github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/stopupdate"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/budgetfixture"
	tasklifetimefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/lifetimefixture"
)

func TestRecoverTaskLifetimeRefusesCooperativeScopeWithoutLaunchIdentity(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	tasklifetimefixture.RecordRecoverableLifetime(t, td, admissionlifetimefixture.CurrentBootID(t))

	if err := guardianrecovery.RecoverTaskLifetime(t.Context(), td); !errors.Is(err, scopeerr.ErrUnverifiableLaunch) {
		t.Fatalf("recovery error = %v, want unverifiable launch", err)
	}
	if _, err := td.ReadLifetimeTermination(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cooperative scope received false termination evidence: %v", err)
	}
}

func TestRecoverTaskLifetimeDoesNotIgnorePresentRecordsWithMissingPreparedInput(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	tasklifetimefixture.RecordRecoverableLifetime(t, td, admissionlifetimefixture.CurrentBootID(t))
	if err := os.Remove(filepath.Join(td.Dir, "brief.md")); err != nil {
		t.Fatal(err)
	}

	err := guardianrecovery.RecoverTaskLifetime(t.Context(), td)
	if !errors.Is(err, taskfault.ErrIdentityMismatch) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("recovery error = %v, want identity mismatch and os.ErrNotExist", err)
	}
}

func TestRecoverTaskLifetimeLeavesActiveOwnerUntouched(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	tasklifetimefixture.RecordRecoverableLifetime(t, td, admissionlifetimefixture.DifferentNativeBootID(t))
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}()

	if err = guardianrecovery.RecoverTaskLifetime(t.Context(), td); !errors.Is(err, guardianrecovery.ErrRecoveryPending) {
		t.Fatalf("recovery error = %v, want pending", err)
	}
	if _, err = td.ReadLifetimeTermination(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("active owner was overwritten: %v", err)
	}
}

func TestUpdateStatusKeepsIntentOnlyLifetimeRunningWhileOwnerBusy(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	_, err := td.RecordLifetimeIntent(lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "pg:" + strings.Repeat("d", 32),
		BootID:    admissionlifetimefixture.CurrentBootID(t),
		Deadline:  time.Now().Add(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}()

	response := controlresponse.New("status")
	var observed projected.Observation
	observation := queueobservation.Observation{Matched: true, State: queueprotocol.StateEnded, NumericTaskID: 7}
	if err = stopupdate.UpdateStatusStops(t.Context(), td, &observed, observation); err != nil {
		t.Fatal(err)
	}
	taskview.Apply(&response, observed, "")
	if response.Liveness != task.LivenessRunning.String() {
		t.Fatalf("liveness = %q, want running while intent owner is active", response.Liveness)
	}
	if response.Pending == nil || response.Pending.Kind != controlresponse.PendingLifetimeFinalization {
		t.Fatalf("pending = %+v, want lifetime finalization", response.Pending)
	}
}

func TestRecoverTaskLifetimeAcceptsChangedBootAsEmptyProof(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	tasklifetimefixture.RecordRecoverableLifetime(t, td, admissionlifetimefixture.DifferentNativeBootID(t))

	if err := guardianrecovery.RecoverTaskLifetime(t.Context(), td); err != nil {
		t.Fatal(err)
	}
	terminated, err := td.HasTerminatedLifetime(lifetimerecord.LifetimeTerminationPreviousBoot)
	if err != nil || !terminated {
		t.Fatalf("changed boot recovery = (%t, %v)", terminated, err)
	}
}

func TestRecoverTaskLifetimeCleansUnregisteredIntentWithoutTerminationEvidence(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	deadline := time.Now().Add(time.Minute)
	_, err := td.RecordLifetimeIntent(lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "pg:" + strings.Repeat("b", 32),
		BootID:    admissionlifetimefixture.CurrentBootID(t),
		Deadline:  deadline,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = guardianrecovery.RecoverTaskLifetime(t.Context(), td); err != nil {
		t.Fatalf("recover unregistered intent: %v", err)
	}
	if _, err = td.ReadLifetimeRegistration(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unregistered intent fabricated registration: %v", err)
	}
	if _, err = td.ReadLifetimeTermination(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unregistered intent fabricated termination: %v", err)
	}
}

func TestRecoverTaskLifetimeBeforeWorkerAcknowledgementRefusesWithoutTerminalProof(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	deadline := time.Now().Add(time.Minute)
	bootID := admissionlifetimefixture.CurrentBootID(t)
	plan := "pg:" + strings.Repeat("c", 32)
	if _, err := td.RecordLifetimeIntent(lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: plan,
		BootID:    bootID,
		Deadline:  deadline,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := td.RecordLifetimeRegistration(lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID:   plan,
		BootID:    bootID,
		Deadline:  deadline,
	}); err != nil {
		t.Fatal(err)
	}
	if err := guardianrecovery.RecoverTaskLifetime(t.Context(), td); !errors.Is(err, scopeerr.ErrUnverifiableLaunch) {
		t.Fatalf("recover pre-ack registration = %v, want ErrUnverifiableLaunch", err)
	}
	if _, err := td.ReadLifetimeTermination(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("pre-ack recovery wrote terminal evidence: %v", err)
	}
}

func TestUpdateStatusKeepsRegisteredLifetimeRunningWhileOwnerBusy(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	tasklifetimefixture.RecordRecoverableLifetime(t, td, admissionlifetimefixture.DifferentNativeBootID(t))
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}()

	response := controlresponse.New("status")
	var observed projected.Observation
	observation := queueobservation.Observation{Matched: true, State: queueprotocol.StateEnded, NumericTaskID: 7}
	if err = stopupdate.UpdateStatusStops(t.Context(), td, &observed, observation); err != nil {
		t.Fatal(err)
	}
	taskview.Apply(&response, observed, "")
	if response.Liveness != task.LivenessRunning.String() {
		t.Fatalf("liveness = %q, want running while lifetime owner is active", response.Liveness)
	}
	if response.Pending == nil || response.Pending.Kind != controlresponse.PendingLifetimeFinalization {
		t.Fatalf("pending = %+v, want lifetime finalization", response.Pending)
	}
	if _, err = td.ReadLifetimeTermination(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("busy lifetime received false termination evidence: %v", err)
	}
}

func TestUpdateStatusKeepsUnprovenRegisteredLifetimeRunning(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	tasklifetimefixture.RecordRecoverableLifetime(t, td, admissionlifetimefixture.CurrentBootID(t))

	response := controlresponse.New("status")
	var observed projected.Observation
	observation := queueobservation.Observation{Matched: true, State: queueprotocol.StateEnded, NumericTaskID: 7}
	err := stopupdate.UpdateStatusStops(t.Context(), td, &observed, observation)
	if !errors.Is(err, scopeerr.ErrUnverifiableLaunch) {
		t.Fatalf("status recovery error = %v, want unverifiable launch", err)
	}
	taskview.Apply(&response, observed, "")
	if response.Liveness != task.LivenessRunning.String() {
		t.Fatalf("liveness = %q, want running without lifetime termination proof", response.Liveness)
	}
	response.SetError(err)
	if fact := response.ControlFact; fact == nil || fact.ResourceID != td.TaskID || fact.ReasonCode != guardianrecovery.OwnerLost || fact.NextAction != "stop_and_report" {
		t.Fatalf("the lost guardian is not named: %+v, %s", fact, response.Error)
	}
}

// A stop record that cannot be read is no proof of an end, so a lifetime that
// is still open stays running beside the fault.
func TestUpdateStatusKeepsUnprovenLifetimeRunningBesideADamagedStop(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	budgetfixture.PrepareAppBudgetRecords(t, td)
	tasklifetimefixture.RecordRecoverableLifetime(t, td, admissionlifetimefixture.CurrentBootID(t))
	stops := filepath.Join(td.Dir, "stop")
	if err := os.MkdirAll(stops, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stops, "unexpected"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var observed projected.Observation
	observation := queueobservation.Observation{Matched: true, State: queueprotocol.StateEnded, NumericTaskID: 7}
	err := stopupdate.UpdateStatusStops(t.Context(), td, &observed, observation)
	if !errors.Is(err, task.ErrEvidenceFault) || observed.Liveness != task.LivenessRunning {
		t.Fatalf("liveness = %v, %v; want running and the fault", observed.Liveness, err)
	}
}

func TestUpdateStatusKeepsHistoricalEndedCompatibility(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)

	response := controlresponse.New("status")
	var observed projected.Observation
	observation := queueobservation.Observation{Matched: true, State: queueprotocol.StateEnded, NumericTaskID: 7}
	if err := stopupdate.UpdateStatusStops(t.Context(), td, &observed, observation); err != nil {
		t.Fatal(err)
	}
	taskview.Apply(&response, observed, "")
	if response.Liveness != task.LivenessEnded.String() {
		t.Fatalf("historical liveness = %q, want ended", response.Liveness)
	}
}

func TestUpdateStatusRecoversLifetimeBeforePublishingStop(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	budgetfixture.PrepareAppBudgetRecords(t, td)
	tasklifetimefixture.RecordRecoverableLifetime(t, td, admissionlifetimefixture.DifferentNativeBootID(t))
	deadline := time.Now().Add(time.Minute)
	permit, err := td.PrepareStop("budget", "budget", deadline)
	if err != nil {
		t.Fatal(err)
	}
	if err = permit.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = permit.Release(); err != nil {
		t.Fatal(err)
	}
	if err = td.RecordStopReplyContext(t.Context(), "budget", stopfacts.StopReplyFacts{NumericTaskID: 7, Action: "kill", Acknowledged: true}); err != nil {
		t.Fatal(err)
	}
	response := controlresponse.New("status")
	var observed projected.Observation
	observation := queueobservation.Observation{Matched: true, State: queueprotocol.StateEnded, NumericTaskID: 7}
	if err = stopupdate.UpdateStatusStops(t.Context(), td, &observed, observation); err != nil {
		t.Fatal(err)
	}
	records, err := td.ReadStopRecords()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].Observation == nil || !records[0].Observation.Terminated {
		t.Fatalf("stop was not published after lifetime recovery: %+v", records)
	}
	taskview.Apply(&response, observed, "")
	if response.Liveness != task.LivenessEnded.String() {
		t.Fatalf("liveness = %q, want ended after lifetime recovery", response.Liveness)
	}
}

func TestRecoverTaskLifetimeRejectsUnknownBootWithoutClosing(t *testing.T) {
	for _, boot := range []string{"different-boot", "darwin:1790770768:55074"} {
		t.Run(boot, func(t *testing.T) {
			store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
			defer lifecyclefixture.CloseAppTestTask(t, store, td)
			tasklifetimefixture.RecordRecoverableLifetime(t, td, boot)
			if err := guardianrecovery.RecoverTaskLifetime(t.Context(), td); !errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("unknown boot recovery = %v", err)
			}
			if _, err := td.ReadLifetimeTerminationContext(t.Context()); !task.RecordAbsent(err) {
				t.Fatalf("unknown epoch wrote termination: %v", err)
			}
			if _, err := td.ReadLifetimeWorkerWaitContext(t.Context()); !task.RecordAbsent(err) {
				t.Fatalf("unknown epoch wrote completion: %v", err)
			}
		})
	}
}

// lifetimeDirectoryBarrierFault fails the lifetime directory barrier that an
// owned recovery repeats before acting on existing evidence.
type lifetimeDirectoryBarrierFault struct {
	faultfixture.BaseFaultInjector

	mu     sync.Mutex
	calls  int
	failAt int
}

func (f *lifetimeDirectoryBarrierFault) OnDirBarrier(path string) error {
	if filepath.Base(path) != "lifetime" {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.calls != f.failAt {
		return nil
	}
	return errors.New("injected lifetime directory barrier failure")
}

// Recovery must not act on lifetime evidence whose durability it cannot
// re-establish: a termination left visible by a failed publication becomes
// authoritative only after the owner repeats the directory barrier (#251).
func TestRecoverTaskLifetimeBarriersExistingEvidenceBeforeActing(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	tasklifetimefixture.RecordRecoverableLifetime(t, td, admissionlifetimefixture.DifferentNativeBootID(t))
	if _, err := td.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationPreviousBoot); err != nil {
		t.Fatal(err)
	}

	// Reacquiring the existing owner lock issues no barrier, so the first
	// lifetime directory barrier is the owner's acknowledgement under the
	// held lease.
	fault := &lifetimeDirectoryBarrierFault{failAt: 1}
	store.SetFaultInjector(fault)
	err := guardianrecovery.RecoverTaskLifetime(t.Context(), td)
	store.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || fault.calls != 1 {
		t.Fatalf("recovery with an unbarriered lifetime directory = %v (barriers %d), want uncertain durability", err, fault.calls)
	}
	if _, readErr := td.ReadLifetimeWorkerWaitContext(t.Context()); !task.RecordAbsent(readErr) {
		t.Fatalf("recovery advanced past unacknowledged evidence: %v", readErr)
	}

	if err = guardianrecovery.RecoverTaskLifetime(t.Context(), td); err != nil {
		t.Fatalf("recovery after a successful barrier: %v", err)
	}
	terminated, err := td.HasTerminatedLifetime(lifetimerecord.LifetimeTerminationPreviousBoot)
	if err != nil || !terminated {
		t.Fatalf("recovered previous-boot termination = (%t, %v)", terminated, err)
	}
}

// recordCooperativeScope records a cooperative registered scope under owner.
func recordCooperativeScope(t *testing.T, td *taskdir.TaskDir, deadline time.Time) {
	t.Helper()
	scope := "pg:" + strings.Repeat("a", 32)
	if _, err := td.RecordLifetimeIntent(lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopePlan: scope, BootID: "replay-boot", Deadline: deadline}); err != nil {
		t.Fatal(err)
	}
	if _, err := td.RecordLifetimeRegistration(lifetimefacts.LifetimeRegistrationFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopeID: scope, BootID: "replay-boot", Deadline: deadline}); err != nil {
		t.Fatal(err)
	}
}

func recordReplayLaunch(t *testing.T, td *taskdir.TaskDir) error {
	t.Helper()
	_, err := td.RecordLifetimeLaunchContext(t.Context(), lifetimefacts.LifetimeLaunchFacts{Sequence: 1, PID: 1<<30 + 1, ProcessStart: "replay-launch-start", PGID: 1<<30 + 1})
	return err
}

func recordUnboundExitWait(td *taskdir.TaskDir) error {
	exitCode := 1
	_, err := td.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{ChildPID: 1 << 30, Result: lifetimerecord.LifetimeWorkerWaitExitError, ExitCode: &exitCode})
	return err
}

// An unbound Wait belongs to a worker that never received its hello, so a
// cooperative scope with a durable launch can never bind it.
func TestTaskStoreRefusesUnboundWaitOverCooperativeLaunch(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}()
	recordCooperativeScope(t, td, time.Now().Add(time.Minute))
	if err = recordReplayLaunch(t, td); err != nil {
		t.Fatal(err)
	}
	if err = recordUnboundExitWait(td); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("unbound Wait over a cooperative launch = %v, want identity mismatch", err)
	}
}

// A replay over a durable Wait and termination resolves the complete closure
// first. When the same contradiction is already durable, the guardian reports
// it instead of ErrTerminalTask (#257).
func TestLifetimeGuardianReplayReportsContradictoryTerminalEvidence(t *testing.T) {
	// NewAppTestTask registers task and store close before the lease cleanup.
	_, td, request := lifecyclefixture.NewAppTestTask(t, false)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Minute)
	recordCooperativeScope(t, td, deadline)
	err = recordUnboundExitWait(td)
	if err == nil {
		err = recordReplayLaunch(t, td)
	}
	if err == nil {
		_, err = td.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationCompleted)
	}
	if err = errors.Join(err, owner.Release()); err != nil {
		t.Fatal(err)
	}

	fixture := testsupport.NewRecordFixture(t, request.RootID, request.TaskID, lifetimerecord.LifetimeOwnerTask, deadline.UTC(), td,
		func(ctx context.Context) (guardiansetup.Owner, error) { return td.AcquireLifetimeOwner(ctx) }, nil)
	runErr := fixture.WaitRun(t)
	if runErr == nil || errors.Is(runErr, task.ErrTerminalTask) {
		t.Fatalf("replay over contradictory evidence = %v, want the contradiction, not a terminal task", runErr)
	}
}

// The valid counterpart: a replay over a complete, resolvable native closure
// stays a terminal refusal after the canonical resolver accepts it.
func TestLifetimeGuardianReplayOverResolvedClosureIsTerminal(t *testing.T) {
	store, td, request := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	deadline := time.Now().Add(time.Minute).UTC()
	acquire := func(ctx context.Context) (guardiansetup.Owner, error) { return td.AcquireLifetimeOwner(ctx) }
	first := testsupport.NewRecordFixture(t, request.RootID, request.TaskID, lifetimerecord.LifetimeOwnerTask, deadline, td, acquire, nil)
	first.Hello(t)
	first.RunCommand(t)
	first.CloseTask(t)
	first.ReleaseWorker()
	if err := first.WaitRun(t); err != nil {
		t.Fatal(err)
	}
	replay := testsupport.NewRecordFixture(t, request.RootID, request.TaskID, lifetimerecord.LifetimeOwnerTask, deadline, td, acquire, nil)
	if runErr := replay.WaitRun(t); !errors.Is(runErr, task.ErrTerminalTask) || errors.Is(runErr, task.ErrEvidenceFault) {
		t.Fatalf("replay over a resolved closure = %v, want only a terminal refusal", runErr)
	}
}
