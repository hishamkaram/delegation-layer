package nativecli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/daemonpid"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/candidate"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/liveconfig"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/liveturn"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/orphanbudget"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativepair"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartview"
	infraclient "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/client"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restarthistory"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	supervisorfixturequeue "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/queue"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// The overlay adds only fixture code to the candidate runner. Its original
// managed main package, app host, journal, authorizers and routing stay real.
// A native component fault model alone cannot satisfy this regression.
func TestSupervisorRuntimeRestartOrphanPublicCLINative(t *testing.T) {
	ctx, cancel := orphanbudget.WorkContext(t)
	defer cancel()
	steps := &orphanbudget.Steps{}
	defer steps.Report(t)
	steps.Begin("check prerequisites")
	originalEnvironment := os.Environ()
	liveRequested := os.Getenv("DELEGATE_TEST_LIVE_CODEX") == "1"
	if liveRequested {
		liveconfig.RequireContext(t, ctx)
	}
	client, daemon := nativepair.RequireWithin(t, ctx)
	if err := ctx.Err(); err != nil {
		t.Fatal(err) // Refuse resource creation after prerequisite observation expired.
	}
	fixture := newRuntimeRestartOrphanCLIFixture(t, client, daemon, originalEnvironment, liveRequested)
	var liveCodex *liveturn.Turn
	if liveRequested {
		liveCodex = newRuntimeRestartLiveCodex(t, fixture, originalEnvironment)
	}
	steps.Begin("build candidate pair")
	candidate.BuildPair(t, ctx, fixture.sourceRoot, fixture.bin)
	steps.Begin("build fault runner")
	candidate.BuildOrphanRunner(t, ctx, fixture.sourceRoot, fixture.base, fixture.bin)
	steps.Begin("start supervisor")
	fixture.EnsureOwner(t, ctx)
	original := fixture.Preflight(t, ctx)
	originalIncarnation := runtimeRestartCLIIncarnation{startup: original, daemon: fixture.ExecutionTarget(t, ctx)}
	token, err := infrarestart.FormatRuntimeRestartReference(original)
	if err != nil {
		t.Fatal(err)
	}
	fault := &runtimeRestartCLIOrphanFault{fixture: fixture}
	t.Cleanup(func() { fault.cleanup(t) })
	if err = os.WriteFile(filepath.Join(fixture.root, ".fixture-restart-crash"), []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}
	steps.Begin("crash successor")
	_, initialCode, initialErr := fixture.Command(ctx, "restart", "--from-startup", token)
	fault.observe(t, ctx, token)
	t.Logf("managed successor died after its real daemon birth; initial exit=%d cause=%s", initialCode, diagnostic.ErrorClass(initialErr))
	steps.Begin("recover restart")
	// The public workflow explicitly permits bounded same-token pending replies.
	// Its existing helper still requires ready and refuses every hard failure.
	completed := fixture.restart(t, ctx, original)
	if completed.FromStartup != token {
		t.Fatal("orphan recovery changed the original restart token")
	}
	successor := fixture.verifyRestart(t, ctx, originalIncarnation, completed)
	orphan, err := processidentity.NewProcessRef(fault.witness.DaemonPID, fault.witness.DaemonStart)
	if err != nil {
		t.Fatal(err)
	}
	if err = processwatch.WaitProcessAbsent(ctx, orphan); err != nil {
		t.Fatalf("recovery retained the orphan daemon: %v", err)
	}
	same, err := processidentity.SameProcess(orphan, successor.daemon)
	if err != nil || same {
		t.Fatalf("recovery reused the orphan without real Wait custody: same=%t err=%v", same, err)
	}
	steps.Begin("verify replay")
	fixture.verifyReplay(t, ctx, originalIncarnation, successor)
	fault.assertRetirementReceipt(t, ctx, token, successor)
	if liveCodex != nil {
		steps.Begin("verify live turn")
		// Admit while the recovered receipt still retains retired_successors;
		// the next ordinary restart legitimately supersedes that receipt.
		liveCodex.Verify(t, ctx)
		liveCodex.AwaitRuntimeQuiescence(t, ctx)
	}
	steps.Begin("restart again")
	// The recovered resident must own a real Wait, including the next shutdown.
	next := fixture.restart(t, ctx, successor.startup)
	fixture.verifyRestart(t, ctx, successor, next)
}

type runtimeRestartCLIOrphanWitness struct {
	From, Successor         string
	OwnerPID, DaemonPID     int
	OwnerStart, DaemonStart string
}
type runtimeRestartCLIOrphanFault struct {
	fixture *Fixture
	witness runtimeRestartCLIOrphanWitness
}

type runtimeRestartOrphanRetirementReceipt struct {
	From              restartstate.RuntimeRestartReference `json:"from"`
	Successor         restartstate.RuntimeRestartReference `json:"successor"`
	Phase             restartstate.RuntimeRestartPhase     `json:"phase"`
	NewPID            int                                  `json:"new_pid"`
	NewProcessStart   string                               `json:"new_process_start"`
	RetiredSuccessors []runtimeRestartOrphanRetiredWitness `json:"retired_successors"`
}

type runtimeRestartOrphanRetiredWitness struct {
	Successor       restartstate.RuntimeRestartReference `json:"successor"`
	NewPID          int                                  `json:"new_pid"`
	NewProcessStart string                               `json:"new_process_start"`
}

func (f *runtimeRestartCLIOrphanFault) assertRetirementReceipt(t *testing.T, ctx context.Context, from string, current runtimeRestartCLIIncarnation) {
	t.Helper()
	currentToken, err := infrarestart.FormatRuntimeRestartReference(current.startup)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := f.readRetirementReceipt(ctx, restartstate.RuntimeRestartReference(from))
	if err != nil {
		t.Fatalf("retained retirement receipt unavailable: %s", diagnostic.ErrorClass(err))
	}
	if receipt.From != restartstate.RuntimeRestartReference(from) || receipt.Phase != restartstate.RuntimeRestartReady || receipt.Successor != restartstate.RuntimeRestartReference(currentToken) || len(receipt.RetiredSuccessors) != 1 {
		t.Fatal("recovery lost its original operation, current ready owner or single retirement witness")
	}
	retired := receipt.RetiredSuccessors[0]
	if retired.Successor != restartstate.RuntimeRestartReference(f.witness.Successor) {
		t.Fatal("retirement witness names a different failed successor")
	}
	assertRuntimeRestartOrphanBirth(t, retired.NewPID, retired.NewProcessStart, f.witness.DaemonPID, f.witness.DaemonStart)
	assertRuntimeRestartOrphanBirth(t, receipt.NewPID, receipt.NewProcessStart, current.daemon.PID(), current.daemon.StartToken())
	t.Log("ready receipt retains the original From, exact S1/D1 retirement witness and current S2/D2")
}

func (f *runtimeRestartCLIOrphanFault) readRetirementReceipt(ctx context.Context, from restartstate.RuntimeRestartReference) (runtimeRestartOrphanRetirementReceipt, error) {
	var receipt runtimeRestartOrphanRetirementReceipt
	if err := f.fixture.requireDeletionIdentity(); err != nil {
		return receipt, err
	}
	err := pueue.WithExistingBootstrapLockContext(ctx, f.fixture.root, func(locked context.Context) error {
		// Control validates the complete record under this same actual EX. The
		// fixture projection only checks the retained private witness payload;
		// it is neither another validator nor lifecycle/recovery authority.
		if _, err := restartview.Observe(locked, f.fixture.root, from); err != nil {
			return err
		}
		data, err := os.ReadFile(filepath.Join(f.fixture.root, ".supervisor", "bootstrap.pending"))
		if err != nil {
			return err
		}
		var envelope struct {
			RuntimeRestart runtimeRestartOrphanRetirementReceipt `json:"runtime_restart"`
		}
		if err = json.Unmarshal(data, &envelope); err != nil {
			return err
		}
		receipt = envelope.RuntimeRestart
		return nil
	})
	return receipt, errors.Join(err, f.fixture.requireDeletionIdentity())
}

func assertRuntimeRestartOrphanBirth(t *testing.T, gotPID int, gotStart string, wantPID int, wantStart string) {
	t.Helper()
	got, err := processidentity.NewProcessRef(gotPID, gotStart)
	if err != nil {
		t.Fatal(err)
	}
	want, err := processidentity.NewProcessRef(wantPID, wantStart)
	if err != nil {
		t.Fatal(err)
	}
	if same, compareErr := processidentity.SameProcess(got, want); compareErr != nil || !same {
		t.Fatalf("retirement receipt changed its independently observed daemon birth: same=%t", same)
	}
}

func (f *runtimeRestartCLIOrphanFault) observe(t *testing.T, ctx context.Context, token string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.fixture.root, ".fixture-restart-orphan"))
	if err != nil {
		t.Fatalf("managed successor never reached its post-birth self-exit gate: %v", err)
	}
	if err = json.Unmarshal(data, &f.witness); err != nil {
		t.Fatal(err)
	}
	if f.witness.From != token {
		t.Fatal("fixture self-exit observed a different original token")
	}
	owner, err := processidentity.NewProcessRef(f.witness.OwnerPID, f.witness.OwnerStart)
	if err != nil {
		t.Fatal(err)
	}
	if err = processwatch.WaitProcessAbsent(ctx, owner); err != nil {
		t.Fatalf("managed successor did not become exactly absent: %v", err)
	}
	daemon, err := processidentity.NewProcessRef(f.witness.DaemonPID, f.witness.DaemonStart)
	if err != nil {
		t.Fatal(err)
	}
	if live, observeErr := processwatch.ProcessPresent(daemon); observeErr != nil || !live {
		t.Fatalf("managed successor's exact daemon did not survive reparenting: live=%t err=%v", live, observeErr)
	}
	from := restartstate.RuntimeRestartReference(token)
	observed, err := restartview.Observe(ctx, f.fixture.root, from)
	if err != nil || observed.Phase != restartstate.RuntimeRestartSuccessorAccepted || string(observed.Successor) != f.witness.Successor {
		t.Fatalf("managed fault missed canonical successor_accepted birth: phase=%s err=%v", observed.Phase, err)
	}
	if err = f.fixture.rememberStartup(f.witness.Successor); err != nil {
		t.Fatal(err)
	}
	f.observeOrphanQueue(t, ctx, from)
}

func (f *runtimeRestartCLIOrphanFault) observeOrphanQueue(t *testing.T, ctx context.Context, from restartstate.RuntimeRestartReference) {
	t.Helper()
	binding, found, err := bindingrecord.Read(f.fixture.root)
	if err != nil || !found {
		t.Fatalf("managed orphan binding unavailable: found=%t err=%v", found, err)
	}
	snapshot, err := supervisorfixturequeue.WaitForEmptySnapshot(ctx, func(attempt context.Context) (queuestatus.QueueSnapshot, error, error) {
		return f.readOrphanSnapshot(attempt, binding, from)
	})
	if err != nil || len(snapshot.Jobs) != 0 {
		t.Fatalf("managed orphan did not answer complete empty status: jobs=%d err=%v", len(snapshot.Jobs), err)
	}
}

func (f *runtimeRestartCLIOrphanFault) readOrphanSnapshot(ctx context.Context, binding supervisorref.SupervisorRef, from restartstate.RuntimeRestartReference) (queuestatus.QueueSnapshot, error, error) {
	if err := f.validateOrphanSnapshot(ctx, binding, from); err != nil {
		return queuestatus.QueueSnapshot{}, err, nil
	}
	client, err := pueue.NewClient(binding, pueue.Options{Environment: f.fixture.environment, WaitForPendingClose: true})
	if err != nil {
		return queuestatus.QueueSnapshot{}, err, nil
	}
	snapshot, readErr := client.Snapshot(ctx)
	if readErr == nil {
		readErr = f.validateOrphanSnapshot(ctx, binding, from)
	}
	return snapshot, readErr, client.CloseAfterPending(readErr)
}

func (f *runtimeRestartCLIOrphanFault) validateOrphanSnapshot(ctx context.Context, binding supervisorref.SupervisorRef, from restartstate.RuntimeRestartReference) error {
	if err := f.fixture.requireDeletionIdentity(); err != nil {
		return err
	}
	for _, process := range []struct {
		pid     int
		start   string
		present bool
	}{{f.witness.OwnerPID, f.witness.OwnerStart, false}, {f.witness.DaemonPID, f.witness.DaemonStart, true}} {
		reference, err := processidentity.NewProcessRef(process.pid, process.start)
		if err != nil {
			return err
		}
		present, err := processwatch.ProcessPresent(reference)
		if err != nil || present != process.present {
			return errors.Join(taskfault.ErrIdentityMismatch, err)
		}
	}
	observed, err := restartview.Observe(ctx, f.fixture.root, from)
	if err != nil || observed.From != from || observed.Binding != binding || observed.Phase != restartstate.RuntimeRestartSuccessorAccepted || string(observed.Successor) != f.witness.Successor || !observed.SuccessorBirthRecorded {
		return errors.Join(taskfault.ErrIdentityMismatch, err)
	}
	pending, err := restartview.Pending(ctx, f.fixture.root)
	if err != nil || !pending {
		return errors.Join(taskfault.ErrIdentityMismatch, err)
	}
	return ctx.Err()
}

func (f *runtimeRestartCLIOrphanFault) cleanup(t *testing.T) {
	t.Helper()
	if f.witness.From == "" {
		return
	}
	if err := f.fixture.requireDeletionIdentity(); err != nil {
		t.Errorf("retained fault fixture after directory identity changed: %v", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	orphan, err := processidentity.NewProcessRef(f.witness.DaemonPID, f.witness.DaemonStart)
	if err != nil {
		t.Errorf("retained fault fixture after invalid orphan identity: %v", err)
		return
	}
	present, observeErr := processwatch.ProcessPresent(orphan)
	if observeErr != nil {
		t.Errorf("retained fault fixture after orphan presence became uncertain: %v", observeErr)
		return
	}
	if !present {
		// A later successful restart may have superseded the old receipt. The
		// exact orphan is gone; ordinary cleanup still owns the current resident.
		return
	}
	observed, err := restartview.Observe(ctx, f.fixture.root, restartstate.RuntimeRestartReference(f.witness.From))
	if err == nil && observed.Phase == restartstate.RuntimeRestartReady {
		return
	}
	if err != nil || string(observed.Successor) != f.witness.Successor {
		t.Errorf("retained fault fixture after uncertain successor: %v", err)
		return
	}
	if err = f.closeOrphanDaemon(ctx); err != nil {
		t.Errorf("retained fault fixture after orphan cleanup: %v", err)
		return
	}
	f.rememberCleanupOwner(t, ctx)
	// Keep started=true: the normal cleanup must stop the selected current owner,
	// prove every recorded owner closed, and retain paths on a subject mismatch.
}

func (f *runtimeRestartCLIOrphanFault) rememberCleanupOwner(t *testing.T, ctx context.Context) {
	t.Helper()
	if err := f.fixture.requireDeletionIdentity(); err != nil {
		t.Errorf("retained fault fixture after directory identity changed: %v", err)
		return
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, f.fixture.root, predicate.Default())
	if err != nil {
		t.Errorf("retained orphan fixture closure reader: %v", err)
		return
	}
	// An empty pending wire report can hide a newly elected recovery resident.
	// Record its authenticated identity so ordinary creator cleanup closes it too.
	current, probeErr := infraclient.ProbeOwner(ctx, reader)
	if probeErr == nil {
		probeErr = f.rememberRecoveryOwner(ctx, reader, current)
	}
	if closeErr := reader.Close(); closeErr != nil {
		t.Errorf("retained orphan fixture reader cleanup: %v", closeErr)
	}
	if probeErr != nil {
		t.Logf("current-owner bookkeeping remains unresolved: %s", diagnostic.ErrorClass(probeErr))
	}
}

func (f *runtimeRestartCLIOrphanFault) rememberRecoveryOwner(ctx context.Context, reader *taskdir.ReadOnlyStore, current infrastartup.StartupReference) error {
	from, err := infrarestart.ParseRuntimeRestartReference(f.witness.From)
	if err != nil {
		return err
	}
	reference := infrarestart.RuntimeRestartReference{RootID: from.RootID, Startup: current}
	if _, err = restarthistory.ReadRuntimeRestartSuccessorContext(ctx, reader, from, reference); err != nil {
		return err
	}
	token, err := infrarestart.FormatRuntimeRestartReference(reference)
	if err != nil {
		return err
	}
	return f.fixture.rememberStartup(token)
}

func (f *runtimeRestartCLIOrphanFault) closeOrphanDaemon(ctx context.Context) error {
	if err := f.fixture.requireDeletionIdentity(); err != nil {
		return err
	}
	daemon, err := processidentity.NewProcessRef(f.witness.DaemonPID, f.witness.DaemonStart)
	if err != nil {
		return err
	}
	binding, found, err := bindingrecord.Read(f.fixture.root)
	if err != nil || !found {
		return errors.Join(infraorigin.ErrIdentity, err)
	}
	err = pueue.WithExistingBootstrapLockContext(ctx, f.fixture.root, func(locked context.Context) error {
		if identityErr := f.fixture.requireDeletionIdentity(); identityErr != nil {
			return identityErr
		}
		client, bindErr := pueue.BindSaved(locked, binding, pueue.Options{Environment: f.fixture.environment, ControlOwnerExecutable: filepath.Join(f.fixture.bin, "delegate-run"), WaitForPendingClose: true})
		if bindErr != nil {
			if client != nil {
				bindErr = errors.Join(bindErr, client.CloseAfterPending(bindErr))
			}
			return bindErr
		}
		closeErr := f.shutdownOrphanDaemon(locked, binding, daemon, client)
		return errors.Join(closeErr, client.CloseAfterPending(closeErr))
	})
	if err != nil {
		return err
	}
	return processwatch.WaitProcessAbsent(ctx, daemon)
}

func (f *runtimeRestartCLIOrphanFault) shutdownOrphanDaemon(ctx context.Context, binding supervisorref.SupervisorRef, daemon processidentity.ProcessRef, client *pueue.Client) error {
	snapshot, err := client.Snapshot(ctx)
	if err != nil {
		return err
	}
	if len(snapshot.Jobs) != 0 {
		return infraorigin.ErrIdentity
	}
	if err = daemonpid.Require(f.fixture.root, binding, daemon); err != nil {
		return err
	}
	if err = client.Shutdown(ctx); err != nil {
		return err
	}
	return client.WaitUnavailable(ctx)
}

func TestRuntimeRestartOrphanCleanupRejectsChangedRoot(t *testing.T) {
	fixture := New(t, "/selected/pueue", "/selected/pueued", filepath.Join("..", "..", "..", ".."))
	if err := os.Mkdir(fixture.root, 0o700); err != nil {
		t.Fatal(err)
	}
	fixture.pinRoot(t)
	original := fixture.root + ".original"
	moved := false
	t.Cleanup(func() {
		if !moved {
			return
		}
		if err := os.Remove(fixture.root); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Error(err)
			return
		}
		if err := os.Rename(original, fixture.root); err != nil {
			t.Error(err)
		}
	})
	if err := os.Rename(fixture.root, original); err != nil {
		t.Fatal(err)
	}
	moved = true
	if err := os.Mkdir(fixture.root, 0o700); err != nil {
		t.Fatal(err)
	}
	fault := runtimeRestartCLIOrphanFault{fixture: fixture, witness: runtimeRestartCLIOrphanWitness{DaemonPID: 17, DaemonStart: "fixture-orphan"}}
	err := fault.closeOrphanDaemon(t.Context())
	if err == nil || !strings.Contains(err.Error(), "owned CLI directory identity changed") {
		t.Fatalf("orphan cleanup reached binding/native work after its pinned root was replaced: %v", err)
	}
}
