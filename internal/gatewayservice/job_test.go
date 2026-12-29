package gatewayservice

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	guilocator "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/locator"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/guijournal"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/launchfixture"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/slotfixture"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/upgradefixture"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/profilelock"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/servicefault"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
)

type guiTestRunner struct {
	manager  *Manager
	base     Runner
	registry *launchfixture.Registry
	wg       sync.WaitGroup
	child    func(context.Context, guiupgrade.Request) (guiupgrade.Result, error)

	printFailure int

	claimPID        int
	claimGate       func()
	claimRefusal    bool
	beforeBootout   func() error
	afterBootout    func() error
	observationGate func()
}

type (
	guiClaimGateKey       struct{}
	guiObservationGateKey struct{}
)

func (r *guiTestRunner) Probe(ctx context.Context, executable string, args []string) (int, error) {
	if len(args) == 2 && strings.Contains(args[1], ".upgrade.") {
		if r.registry.Present(args[1]) {
			return 0, ctx.Err()
		}
		return 113, ctx.Err()
	}
	return r.base.Probe(ctx, executable, args)
}

func (r *guiTestRunner) Run(ctx context.Context, executable string, args []string) (Result, error) {
	if args[0] == "bootstrap" && strings.Contains(args[2], ".gui-upgrade") {
		request, err := r.manager.slot.Request(filepath.Base(filepath.Dir(args[2])))
		if err != nil {
			return Result{}, err
		}
		target := r.manager.guiUpgradeTarget(request)
		r.registry.Bootstrap(target)
		r.wg.Add(1)
		child, cancel := context.WithDeadline(context.WithoutCancel(ctx), request.Deadline)
		go func() {
			defer cancel()
			r.runChild(child, request)
		}()
		return Result{}, nil
	}
	if len(args) == 2 && strings.Contains(args[1], ".upgrade.") {
		return r.runGUIObservation(ctx, args)
	}
	return r.base.Run(ctx, executable, args)
}

func (r *guiTestRunner) runGUIObservation(ctx context.Context, args []string) (Result, error) {
	if args[0] == "print" && ctx.Value(guiObservationGateKey{}) != nil && r.observationGate != nil {
		r.observationGate()
	}
	if args[0] == "bootout" && r.beforeBootout != nil {
		if err := r.beforeBootout(); err != nil {
			return Result{}, err
		}
	}
	out, code := r.registry.Observe(args[0], args[1], r.claimPID, r.printFailure)
	result := Result{Stdout: out, ExitCode: code}
	if args[0] == "bootout" && r.afterBootout != nil {
		if err := r.afterBootout(); err != nil {
			return result, err
		}
	}
	if ctx.Value(guiClaimGateKey{}) != nil && r.claimGate != nil {
		r.claimGate()
	}
	return result, ctx.Err()
}

type guiObservedResult struct {
	result guiupgrade.Result
	err    error
}

func gateGUIObservation(t *testing.T, ctx context.Context, runner *guiTestRunner) (context.Context, <-chan struct{}, func()) {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	var enteredOnce, releaseOnce sync.Once
	runner.observationGate = func() { enteredOnce.Do(func() { close(entered) }); <-release }
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	return context.WithValue(ctx, guiObservationGateKey{}, true), entered, unblock
}

func startGUIObservedJob(t *testing.T, f *serviceFixture, request guiupgrade.Request) guiupgrade.Request {
	t.Helper()
	var selected guiupgrade.Request
	if err := f.manager.WithProfileLock(f.ctx, func() error {
		var err error
		selected, _, err = f.manager.prepareGUIUpgrade(f.ctx, request)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.bootstrapGUIUpgrade(f.ctx, selected); err != nil {
		t.Fatal(err)
	}
	return selected
}

func TestGUIUpgradeConcurrentSuccessPublicationWinsStaleAbsence(t *testing.T) {
	for _, exitCode := range []int{0, 1} {
		t.Run(fmt.Sprint(exitCode), func(t *testing.T) { testGUIConcurrentPublication(t, exitCode) })
	}
}

func testGUIConcurrentPublication(t *testing.T, exitCode int) {
	t.Helper()
	f, runner, request := newGUIUpgradeTest(t)
	claimed, releaseChild := make(chan struct{}), make(chan struct{})
	var childOnce sync.Once
	unblockChild := func() { childOnce.Do(func() { close(releaseChild) }) }
	t.Cleanup(unblockChild)
	runner.child = func(_ context.Context, r guiupgrade.Request) (guiupgrade.Result, error) {
		close(claimed)
		<-releaseChild
		return upgradefixture.Reply(r, exitCode, "", "", false), nil
	}
	selected := startGUIObservedJob(t, f, request)
	select {
	case <-claimed:
	case <-f.ctx.Done():
		t.Fatal("actual child did not acquire its claim")
	}
	ctx, printing, releasePrint := gateGUIObservation(t, f.ctx, runner)
	returned := make(chan guiObservedResult, 1)
	var observer sync.WaitGroup
	observer.Go(func() {
		result, err := f.manager.RunGUIUpgrade(ctx, request)
		returned <- guiObservedResult{result, err}
	})
	t.Cleanup(func() { unblockChild(); releasePrint(); observer.Wait() })
	select {
	case <-printing:
	case <-f.ctx.Done():
		t.Fatal("observer did not reach print after missing-result read")
	}
	unblockChild()
	runner.wg.Wait() // Claim.Finish has durably published before the OS edge's natural exit.
	releasePrint()
	observed := <-returned
	assertGUIConcurrentResult(t, f.manager, selected, observed, runner.registry.Starts(), exitCode)
}

func assertGUIConcurrentResult(t *testing.T, manager *Manager, request guiupgrade.Request, observed guiObservedResult, starts, exitCode int) {
	t.Helper()
	expected := upgradefixture.Reply(request, exitCode, "", "", false)
	if observed.err != nil || observed.result.ExitCode != exitCode || !bytes.Equal(observed.result.Response, expected.Response) || starts != 1 {
		t.Fatalf("committed successful child result lost to stale absence: starts=%d err=%v", starts, observed.err)
	}
	if _, found, err := manager.slot.NotStarted(request); err != nil || found {
		t.Fatalf("successful claimed child gained no-start proof: %v", err)
	}
	for _, marker := range []string{"joined", "cleaned"} {
		if found, err := manager.slot.Marker(request, marker); err != nil || !found {
			t.Fatalf("successful child was not joined/cleaned: %s %v", marker, err)
		}
	}
}

func TestGUIUpgradeCommittedNoStartProofDisagreementRemainsHard(t *testing.T) {
	f, _, request := stageGUINoStartJob(t)
	proof := guiupgrade.NotStartedProof{Invocation: request.Invocation, ExitCode: 1}
	if err := f.manager.recordGUINotStarted(f.ctx, request, proof); err != nil {
		t.Fatal(err)
	}
	conflicting := proof
	conflicting.ExitCode = 2
	if err := f.manager.recordGUINotStarted(f.ctx, request, conflicting); !errors.Is(err, guiupgrade.ErrRecord) || servicefault.IsPending(err) {
		t.Fatalf("conflicting positive no-start evidence became pending: %v", err)
	}
	if observed, found, err := f.manager.slot.NotStarted(request); err != nil || !found || observed != proof {
		t.Fatalf("conflicting observation replaced committed proof: %+v %v", observed, err)
	}
}

func TestGUIUpgradeConcurrentNoStartProofWinsAbsentJob(t *testing.T) {
	f, runner, request := newGUIUpgradeTest(t)
	runner.claimPID, runner.claimRefusal = -1, true
	selected := startGUIObservedJob(t, f, request)
	runner.wg.Wait() // A real refused claim, no result and a known nonzero exit.
	ctx, printing, releasePrint := gateGUIObservation(t, f.ctx, runner)
	returned := make(chan guiObservedResult, 1)
	var observer sync.WaitGroup
	observer.Go(func() {
		result, err := f.manager.RunGUIUpgrade(ctx, request)
		returned <- guiObservedResult{result, err}
	})
	t.Cleanup(func() { releasePrint(); observer.Wait() })
	select {
	case <-printing:
	case <-f.ctx.Done():
		t.Fatal("observer did not reach print after missing-proof read")
	}
	_, concurrentErr := f.manager.RunGUIUpgrade(f.ctx, request)
	var concurrent *guiupgrade.NotStartedError
	if !errors.As(concurrentErr, &concurrent) {
		t.Fatalf("second observer did not publish/clean positive no-start: %v", concurrentErr)
	}
	releasePrint() // The first print now returns113 after the second observer's bootout.
	observed := <-returned
	var notStarted *guiupgrade.NotStartedError
	if !errors.As(observed.err, &notStarted) || notStarted.ExitCode != 1 || len(observed.result.Response) != 0 || runner.registry.Starts() != 1 {
		t.Fatalf("committed no-start proof lost to absent job: starts=%d err=%v", runner.registry.Starts(), observed.err)
	}
	if cleaned, err := f.manager.slot.Marker(selected, "cleaned"); err != nil || !cleaned {
		t.Fatalf("concurrent no-start cleanup lost: %v", err)
	}
}

func TestGUIUpgradeObservationBoundsManagerPolling(t *testing.T) {
	f, runner, request := newGUIUpgradeTest(t)
	var selected guiupgrade.Request
	if err := f.manager.WithProfileLock(f.ctx, func() error {
		var err error
		selected, _, err = f.manager.prepareGUIUpgrade(f.ctx, request)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	runner.registry.SeedRunning(f.manager.guiUpgradeTarget(selected))
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		returned := make(chan error, 1)
		go func() { _, err := f.manager.observeGUIUpgrade(ctx, selected); returned <- err }()
		synctest.Wait()
		time.Sleep(time.Minute)
		if err := <-returned; !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, guiupgrade.ErrUnknown) {
			t.Fatalf("bounded observer lost original deadline: %v", err)
		}
		prints := runner.registry.Prints()
		if prints < 2 || prints > 70 {
			t.Fatalf("one minute of waiting launched %d manager observations; want 2..70", prints)
		}
	})
}

func TestGUIUpgradePreclaimRefusalRequiresExplicitNewInvocation(t *testing.T) {
	for _, retarget := range []bool{false, true} {
		t.Run(fmt.Sprint(retarget), func(t *testing.T) { testGUIPreclaimRetry(t, retarget) })
	}
}

func testGUIPreclaimRetry(t *testing.T, retarget bool) {
	t.Helper()
	f, runner, request := newGUIUpgradeTest(t)
	runner.claimPID, runner.claimRefusal = -1, true
	result, err := f.manager.RunGUIUpgrade(f.ctx, request)
	if err == nil || errors.Is(err, guiupgrade.ErrUnknown) || len(result.Response) != 0 || runner.registry.Starts() != 1 {
		t.Fatalf("proven preclaim refusal stayed unknown or relaunched: starts=%d err=%v", runner.registry.Starts(), err)
	}
	first, _, readErr := f.manager.slot.Active()
	if readErr != nil {
		t.Fatal(readErr)
	}
	runner.claimPID, runner.claimRefusal = 0, false
	if retarget {
		request.Executable = upgradefixture.RetargetExecutable(t)
	}
	result, err = f.manager.RunGUIUpgrade(f.ctx, request)
	if err != nil || result.ExitCode != 0 || runner.registry.Starts() != 2 {
		t.Fatalf("explicit retry could not replace proven no-start invocation: starts=%d err=%v", runner.registry.Starts(), err)
	}
	next, _, readErr := f.manager.slot.Active()
	if readErr != nil || next.Invocation == first.Invocation || next.SavedSource != first.SavedSource || next.RuntimePATH != first.RuntimePATH {
		t.Fatalf("no-start retry reused old invocation or lost source/PATH: %v", readErr)
	}
}

func TestGUIUpgradeNoStartRetryRetainsIntent(t *testing.T) {
	for _, kind := range []string{"exact operation", "reduced authority", "source"} {
		t.Run(kind, func(t *testing.T) {
			f, runner, request := newGUIUpgradeTest(t)
			switch kind {
			case "exact operation":
				request.ExpectedOperation = "upgrade-v1:" + strings.Repeat("a", 32)
			case "reduced authority":
				request.NoNewNativeOperation = true
			}
			runner.claimPID, runner.claimRefusal = -1, true
			_, err := f.manager.RunGUIUpgrade(f.ctx, request)
			var notStarted *guiupgrade.NotStartedError
			if !errors.As(err, &notStarted) {
				t.Fatal(err)
			}
			if kind == "source" {
				request.SavedSource.Executable += "-other"
			} else {
				request.Executable = upgradefixture.RetargetExecutable(t)
			}
			if _, err = f.manager.RunGUIUpgrade(f.ctx, request); !errors.Is(err, task.ErrRequestConflict) || runner.registry.Starts() != 1 {
				t.Fatalf("known no-start relaxed %s: starts=%d err=%v", kind, runner.registry.Starts(), err)
			}
		})
	}
}

func TestGUIUpgradeNoStartObservationFencesLateClaim(t *testing.T) {
	f, runner, request := newGUIUpgradeTest(t)
	var selected guiupgrade.Request
	if err := f.manager.WithProfileLock(f.ctx, func() error {
		var err error
		selected, _, err = f.manager.prepareGUIUpgrade(f.ctx, request)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	target := f.manager.guiUpgradeTarget(selected)
	runner.registry.SeedRunning(target)
	checked, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	runner.claimGate = func() { close(checked); <-release }
	returned := make(chan error, 1)
	var child sync.WaitGroup
	child.Go(func() {
		claim, err := f.manager.ClaimGUIUpgrade(context.WithValue(f.ctx, guiClaimGateKey{}, true), selected)
		if err == nil {
			err = claim.Finish(upgradefixture.Reply(selected, 0, "", "", false))
		}
		returned <- err
	})
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }); child.Wait() })
	select {
	case <-checked:
	case <-f.ctx.Done():
		t.Fatal("claim did not reach supplementary PID observation")
	}
	runner.registry.Exit(target, 1, nil)
	_, observationErr := f.manager.RunGUIUpgrade(f.ctx, request)
	releaseOnce.Do(func() { close(release) })
	if claimErr := <-returned; claimErr == nil {
		t.Fatalf("late child acquired effect authority after no-start observation: observer=%v", observationErr)
	}
	if observationErr == nil || errors.Is(observationErr, guiupgrade.ErrUnknown) {
		t.Fatalf("positive no-start observation remained unknown: %v", observationErr)
	}
}

func TestGUIUpgradeNoStartCleanupCrashResumesSameSeed(t *testing.T) {
	for _, afterBootout := range []bool{false, true} {
		t.Run(fmt.Sprint(afterBootout), func(t *testing.T) { testGUINoStartCleanupCrash(t, afterBootout) })
	}
}

func stageGUINoStartJob(t *testing.T) (*serviceFixture, *guiTestRunner, guiupgrade.Request) {
	t.Helper()
	f, runner, request := newGUIUpgradeTest(t)
	request.ExpectedOperation = "upgrade-v1:" + strings.Repeat("a", 32)
	if err := f.manager.WithProfileLock(f.ctx, func() error {
		var err error
		request, _, err = f.manager.prepareGUIUpgrade(f.ctx, request)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// The OS edge supplies a previously launched exact-job exit. No real
	// process or Native operation is created by this private-record fixture.
	runner.registry.Exit(f.manager.guiUpgradeTarget(request), 1, nil)
	return f, runner, request
}

func testGUINoStartCleanupCrash(t *testing.T, afterBootout bool) {
	t.Helper()
	f, runner, request := newGUIUpgradeTest(t)
	request.ExpectedOperation = "upgrade-v1:" + strings.Repeat("a", 32)
	runner.claimPID, runner.claimRefusal = -1, true
	proofSeen, crash := injectGUINoStartCleanupCrash(f.manager, runner, afterBootout)
	_, err := f.manager.RunGUIUpgrade(f.ctx, request)
	if !errors.Is(err, crash) || !*proofSeen || runner.registry.Starts() != 1 {
		t.Fatalf("cleanup preceded durable no-start proof or lost its fault: starts=%d proof=%t err=%v", runner.registry.Starts(), *proofSeen, err)
	}
	first, _, err := f.manager.slot.Active()
	if err != nil {
		t.Fatal(err)
	}
	runner.beforeBootout, runner.afterBootout = nil, nil
	_, err = f.manager.RunGUIUpgrade(f.ctx, request)
	var notStarted *guiupgrade.NotStartedError
	if !errors.As(err, &notStarted) || notStarted.ExitCode != 1 || runner.registry.Starts() != 1 {
		t.Fatalf("cleanup crash lost positive proof or rebootstrapped: starts=%d err=%v", runner.registry.Starts(), err)
	}
	if cleaned, readErr := f.manager.slot.Marker(first, "cleaned"); readErr != nil || !cleaned {
		t.Fatalf("cleanup did not resume from durable proof: %v", readErr)
	}
	runner.claimPID, runner.claimRefusal = 0, false
	runner.child = func(_ context.Context, r guiupgrade.Request) (guiupgrade.Result, error) {
		return upgradefixture.Reply(r, 0, r.ExpectedOperation, "completed", false), nil
	}
	result, err := f.manager.RunGUIUpgrade(f.ctx, request)
	if err != nil || result.OperationID != request.ExpectedOperation || runner.registry.Starts() != 2 {
		t.Fatalf("explicit sameA retry changed operation: starts=%d err=%v", runner.registry.Starts(), err)
	}
	assertGUINoStartSeedPreserved(t, f.manager, first)
}

func injectGUINoStartCleanupCrash(manager *Manager, runner *guiTestRunner, afterBootout bool) (*bool, error) {
	proofSeen := new(bool)
	crash := errors.New("owned cleanup interruption")
	runner.beforeBootout = func() error {
		active, _, err := manager.slot.Active()
		if err != nil {
			return err
		}
		_, *proofSeen, err = manager.slot.NotStarted(active)
		if !afterBootout {
			err = errors.Join(err, crash)
		}
		return err
	}
	if afterBootout {
		runner.afterBootout = func() error { return crash }
	}
	return proofSeen, crash
}

func assertGUINoStartSeedPreserved(t *testing.T, manager *Manager, request guiupgrade.Request) {
	t.Helper()
	next, _, err := manager.slot.Active()
	if err != nil || next.Invocation == request.Invocation || next.SavedSource != request.SavedSource || next.ExpectedOperation != request.ExpectedOperation || next.RuntimePATH != request.RuntimePATH {
		t.Fatalf("cleanup recovery lost immutable seed: %v", err)
	}
}

func TestGUIUpgradeNoStartRolloverRecoversPublishedSeed(t *testing.T) {
	f, runner, request := stageGUINoStartJob(t)
	if err := f.manager.recordGUINotStarted(f.ctx, request, guiupgrade.NotStartedProof{Invocation: request.Invocation, ExitCode: 1}); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.cleanupGUIJob(f.ctx, request); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.WithProfileLock(f.ctx, func() error {
		slotfixture.ReconciliationCrash(t, f.manager.slot, request, request.ExpectedOperation, true)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	runner.child = func(_ context.Context, r guiupgrade.Request) (guiupgrade.Result, error) {
		return upgradefixture.Reply(r, 0, r.ExpectedOperation, "completed", false), nil
	}
	result, err := f.manager.RunGUIUpgrade(f.ctx, request)
	if err != nil || result.OperationID != request.ExpectedOperation || runner.registry.Starts() != 1 {
		t.Fatalf("published no-start seed could not resume exactA: %v", err)
	}
}

func TestGUIUpgradeNoStartEvidenceRemainsConservative(t *testing.T) {
	for _, kind := range []string{"absent job", "zero exit", "claimed", "claimed zero exit", "held alive", "bad alive", "bad claim", "bad proof", "proof and claim", "proof and result", "proof and held alive", "manager fault"} {
		t.Run(kind, func(t *testing.T) {
			f, runner, request := stageGUINoStartJob(t)
			wanted := setGUINoStartFault(t, f.manager, runner, request, kind)
			_, err := f.manager.RunGUIUpgrade(f.ctx, request)
			var notStarted *guiupgrade.NotStartedError
			if !errors.Is(err, wanted) || errors.As(err, &notStarted) || runner.registry.Starts() != 0 {
				t.Fatalf("invalid %s became positive no-start: starts=%d err=%v", kind, runner.registry.Starts(), err)
			}
		})
	}
}

func setGUINoStartFault(t *testing.T, manager *Manager, runner *guiTestRunner, request guiupgrade.Request, kind string) error {
	t.Helper()
	var err error
	wanted := guiupgrade.ErrRecord
	switch kind {
	case "absent job":
		runner.registry.Remove(manager.guiUpgradeTarget(request))
		wanted = guiupgrade.ErrUnknown
	case "zero exit":
		runner.registry.Exit(manager.guiUpgradeTarget(request), 0, nil)
	case "claimed", "claimed zero exit":
		err = manager.slot.WriteMarker(request, "claim")
		if kind == "claimed zero exit" {
			runner.registry.Exit(manager.guiUpgradeTarget(request), 0, nil)
		}
		wanted = guiupgrade.ErrUnknown
	case "held alive":
		slotfixture.HoldAlive(t, manager.slot.File(request, "alive"))
		wanted = guiupgrade.ErrUnknown
	case "bad alive":
		// A restrictive umask would otherwise create a valid private file.
		path := manager.slot.File(request, "alive")
		if err = os.WriteFile(path, nil, 0o600); err == nil {
			err = os.Chmod(path, 0o644)
		}
	case "bad claim":
		err = os.WriteFile(manager.slot.File(request, "claim"), []byte("{"), 0o600)
	case "bad proof":
		err = guijournal.WriteJSON(manager.slot.File(request, "not_started"), guiupgrade.NotStartedProof{Invocation: request.Invocation})
	case "proof and claim":
		err = errors.Join(guijournal.WriteJSON(manager.slot.File(request, "not_started"), guiupgrade.NotStartedProof{Invocation: request.Invocation, ExitCode: 1}), manager.slot.WriteMarker(request, "claim"))
	case "proof and result":
		err = errors.Join(guijournal.WriteJSON(manager.slot.File(request, "not_started"), guiupgrade.NotStartedProof{Invocation: request.Invocation, ExitCode: 1}), guijournal.WriteJSON(manager.slot.File(request, "result.json"), upgradefixture.Reply(request, 0, "", "", false)))
	case "proof and held alive":
		err = errors.Join(guijournal.WriteJSON(manager.slot.File(request, "not_started"), guiupgrade.NotStartedProof{Invocation: request.Invocation, ExitCode: 1}), manager.slot.WriteMarker(request, "cleaned"))
		slotfixture.HoldAlive(t, manager.slot.File(request, "alive"))
		wanted = guiupgrade.ErrUnknown
	case "manager fault":
		runner.printFailure = 7
		wanted = servicefault.ErrManager
	}
	if err != nil {
		t.Fatal(err)
	}
	return wanted
}

func TestGUIUpgradeInitialVerificationRetryPreservesGuards(t *testing.T) {
	for _, kind := range []string{"legacy phase", "post phase", "exact operation", "reduced authority", "changed source", "changed root", "handoff observation"} {
		t.Run(kind, func(t *testing.T) { testGUIInitialRetryGuard(t, kind) })
	}
}

func testGUIInitialRetryGuard(t *testing.T, kind string) {
	t.Helper()
	f, runner, request := newGUIUpgradeTest(t)
	phase := "verify_initial_installation"
	switch kind {
	case "legacy phase":
		phase = "verify_selected_installation"
	case "post phase":
		phase = "verify_transitioned_installation"
	case "exact operation":
		request.ExpectedOperation = "upgrade-v1:" + strings.Repeat("a", 32)
	case "reduced authority":
		request.NoNewNativeOperation = true
	}
	runner.child = func(_ context.Context, r guiupgrade.Request) (guiupgrade.Result, error) {
		return upgradefixture.VerificationFailure(r, phase, kind == "handoff observation")
	}
	if _, err := f.manager.RunGUIUpgrade(f.ctx, request); err != nil {
		t.Fatal(err)
	}
	switch kind {
	case "changed source":
		request.SavedSource.Executable += "-other"
	case "changed root":
		request.Root += "-other"
	}
	if kind == "exact operation" || kind == "reduced authority" {
		request.Executable = upgradefixture.RetargetExecutable(t)
	}
	if _, err := f.manager.RunGUIUpgrade(f.ctx, request); err == nil || runner.registry.Starts() != 1 {
		t.Fatalf("initial verification recovery relaxed %s: starts=%d err=%v", kind, runner.registry.Starts(), err)
	}
}

func TestGUIUpgradeInitialVerificationRetargetCrashRecovery(t *testing.T) {
	f, runner, request := newGUIUpgradeTest(t)
	runner.child = func(_ context.Context, r guiupgrade.Request) (guiupgrade.Result, error) {
		return upgradefixture.VerificationFailure(r, "verify_initial_installation", false)
	}
	if _, err := f.manager.RunGUIUpgrade(f.ctx, request); err != nil {
		t.Fatal(err)
	}
	old, _, err := f.manager.slot.Active()
	if err != nil {
		t.Fatal(err)
	}
	next := old
	next.Executable = upgradefixture.RetargetExecutable(t)
	if err = f.manager.WithProfileLock(f.ctx, func() error {
		next = slotfixture.ReconciliationCrash(t, f.manager.slot, next, "", true)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	request.Executable = next.Executable
	runner.child = nil
	result, err := f.manager.RunGUIUpgrade(f.ctx, request)
	if err != nil || result.ExitCode != 0 || runner.registry.Starts() != 2 {
		t.Fatalf("fresh retarget publication crash lost recovery: starts=%d err=%v", runner.registry.Starts(), err)
	}
	active, found, err := f.manager.slot.Active()
	if err != nil || !found || active.SavedSource != old.SavedSource || active.RuntimePATH != old.RuntimePATH || active.ExpectedOperation != "" || active.NoNewNativeOperation {
		t.Fatalf("fresh retarget crash changed source, PATH or authority: %v", err)
	}
}

func TestGUIUpgradeAliveRecordFaultIsNotPolledIntoDeadline(t *testing.T) {
	f, runner, request := newGUIUpgradeTest(t)
	runner.child = func(_ context.Context, r guiupgrade.Request) (guiupgrade.Result, error) {
		err := os.Chmod(f.manager.slot.File(r, "alive"), 0o644)
		return upgradefixture.Reply(r, 0, "", "", false), err
	}
	_, err := f.manager.RunGUIUpgrade(f.ctx, request)
	if !errors.Is(err, guiupgrade.ErrRecord) || servicefault.IsPending(err) || errors.Is(err, context.DeadlineExceeded) || f.ctx.Err() != nil {
		t.Fatalf("concrete alive fault was lost to pending/expiry: %v", err)
	}
}

func TestGUIUpgradeManagerPrintFaultRemainsHardWithAndWithoutResult(t *testing.T) {
	for _, withResult := range []bool{false, true} {
		t.Run(fmt.Sprint(withResult), func(t *testing.T) {
			f, runner, request := newGUIPrintFailureFixture(t, withResult)
			runner.printFailure = 7
			_, err := f.manager.RunGUIUpgrade(f.ctx, request)
			if !errors.Is(err, servicefault.ErrManager) || !errors.Is(err, guiupgrade.ErrUnknown) {
				t.Fatalf("manager failure became pure uncertainty: %v", err)
			}
		})
	}
}

func (r *guiTestRunner) runChild(ctx context.Context, request guiupgrade.Request) {
	defer r.wg.Done()
	claim, err := r.manager.ClaimGUIUpgrade(ctx, request)
	result := upgradefixture.Reply(request, 0, "", "", false)
	if err == nil {
		if r.child != nil {
			result, err = r.child(ctx, request)
		}
		err = errors.Join(err, claim.Finish(result))
	}

	code := result.ExitCode
	if err != nil {
		code = 1
	}
	if r.claimRefusal && errors.Is(err, servicefault.ErrGUIRequired) {
		err = nil
	}
	r.registry.Exit(r.manager.guiUpgradeTarget(request), code, err)
}

func newGUIUpgradeTest(t *testing.T) (*serviceFixture, *guiTestRunner, guiupgrade.Request) {
	t.Helper()
	f := newServiceFixture(t, servicedef.MacOS)
	if _, err := f.manager.Install(f.ctx); err != nil {
		t.Fatal(err)
	}
	runner := &guiTestRunner{manager: f.manager, base: f.runner, registry: launchfixture.New()}
	f.manager.config.Runner = runner
	t.Cleanup(func() {
		runner.wg.Wait()
		if err := runner.registry.ChildError(); err != nil {
			t.Error(err)
		}
	})
	request := upgradefixture.Request(f.manager.config.ProfileDirectory, f.manager.config.Executable)
	return f, runner, request
}

func TestGUIUpgradeSingleFlightReleasesProfileCoordination(t *testing.T) {
	f, runner, request := newGUIUpgradeTest(t)
	wantPATH := f.manager.config.Path
	f.manager.config.Path = "/ambient/gui/only"
	entered, release := make(chan struct{}), make(chan struct{})
	runner.child = func(ctx context.Context, r guiupgrade.Request) (guiupgrade.Result, error) {
		err := profilelock.WithProfileLock(ctx, r.Profile, func() error {
			if r.RuntimePATH != wantPATH || r.PATHSource != "existing_definition" {
				return errors.New("ambient PATH replaced installed configuration")
			}
			close(entered)
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
		return upgradefixture.Reply(r, 0, "", "", false), err
	}
	type observed struct {
		result guiupgrade.Result
		err    error
	}
	results := make(chan observed, 2)
	var callers sync.WaitGroup
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(func() { unblock(); callers.Wait() })
	call := func() { result, err := f.manager.RunGUIUpgrade(f.ctx, request); results <- observed{result, err} }
	callers.Go(call)
	select {
	case <-entered:
	case <-f.ctx.Done():
		t.Fatal("GUI child could not acquire the real profile lock while parent waited")
	}
	// A second observer may join an accepted live job. Before bootstrap has
	// returned, an attempted-but-absent job is conservatively unknown instead.
	callers.Go(call)
	unblock()
	callers.Wait()
	first, second := <-results, <-results
	if first.err != nil || second.err != nil || first.result.Invocation != second.result.Invocation || runner.registry.Starts() != 1 {
		t.Fatalf("concurrent explicit observation duplicated bootstrap: starts=%d first=%v second=%v", runner.registry.Starts(), first.err, second.err)
	}
}

func TestGUIUpgradeRolloverRecoversBothPublicationWindows(t *testing.T) {
	for _, afterPointer := range []bool{false, true} {
		t.Run(fmt.Sprint(afterPointer), func(t *testing.T) { testGUIRolloverWindow(t, afterPointer) })
	}
}

func testGUIRolloverWindow(t *testing.T, afterPointer bool) {
	t.Helper()
	f, runner, request := newGUIUpgradeTest(t)
	operation := "upgrade-v1:" + strings.Repeat("b", 32)
	runner.child = func(_ context.Context, r guiupgrade.Request) (guiupgrade.Result, error) {
		return upgradefixture.Reply(r, 3, operation, "migrating", true), nil
	}
	if _, err := f.manager.RunGUIUpgrade(f.ctx, request); err != nil {
		t.Fatal(err)
	}
	old, found, err := f.manager.slot.Active()
	if err != nil || !found {
		t.Fatal(err)
	}
	next := slotfixture.ReconciliationCrash(t, f.manager.slot, old, operation, afterPointer)
	// Simulated process loss here: no attempted marker means this staging
	// invocation was never launchable. The old pending A seed still exists.
	if _, err = os.Stat(f.manager.slot.File(old, "request.json")); err != nil {
		t.Fatal("old pending seed disappeared before replacement publication")
	}
	result, err := f.manager.RunGUIUpgrade(f.ctx, request)
	if err != nil || runner.registry.Starts() != 2 || result.OperationID != operation || result.Invocation == next.Invocation {
		t.Fatalf("crash window lost same-A recovery or replayed staged bootstrap: starts=%d result=%+v err=%v", runner.registry.Starts(), result, err)
	}
	active, _, err := f.manager.slot.Active()
	if err != nil || active.ExpectedOperation != operation || active.RuntimePATH != old.RuntimePATH {
		t.Fatal("recovered invocation rebased pending A or PATH")
	}
}

func TestGUIUpgradeDuplicateChildClaimRefusesBeforeEffects(t *testing.T) {
	f, runner, request := newGUIUpgradeTest(t)
	runner.child = func(ctx context.Context, r guiupgrade.Request) (guiupgrade.Result, error) {
		duplicate, err := f.manager.ClaimGUIUpgrade(ctx, r)
		if err == nil || duplicate != nil {
			return guiupgrade.Result{}, errors.New("stale claim was accepted")
		}
		return upgradefixture.Reply(r, 0, "", "", false), nil
	}
	if _, err := f.manager.RunGUIUpgrade(f.ctx, request); err != nil || runner.registry.Starts() != 1 {
		t.Fatalf("exclusive child claim failed: starts=%d err=%v", runner.registry.Starts(), err)
	}
}

func TestGUIUpgradeMissingGUIAndCanceledCallerCreateNoSlot(t *testing.T) {
	for _, canceled := range []bool{false, true} {
		t.Run(fmt.Sprint(canceled), func(t *testing.T) {
			f, runner, request := newGUIUpgradeTest(t)
			ctx, cancel := context.WithCancel(f.ctx)
			defer cancel()
			want := servicefault.ErrGUIRequired
			if canceled {
				cancel()
				want = context.Canceled
			} else {
				f.runner.probeResults = []probeResult{{code: 113}}
			}
			if _, err := f.manager.RunGUIUpgrade(ctx, request); !errors.Is(err, want) || runner.registry.Starts() != 0 {
				t.Fatalf("invalid caller launched work: starts=%d err=%v", runner.registry.Starts(), err)
			}
			if _, err := os.Lstat(f.manager.slot.Path()); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("invalid caller created job resources: %v", err)
			}
		})
	}
}

func TestGUIUpgradeParentCancellationDoesNotRenewOrCancelChildDeadline(t *testing.T) {
	f, runner, request := newGUIUpgradeTest(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	var caller sync.WaitGroup
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		caller.Wait()
	})
	runner.child = func(ctx context.Context, r guiupgrade.Request) (guiupgrade.Result, error) {
		deadline, ok := ctx.Deadline()
		if !ok || !deadline.Equal(r.Deadline) {
			return guiupgrade.Result{}, errors.New("child renewed original deadline")
		}
		close(entered)
		select {
		case <-release:
			return upgradefixture.Reply(r, 0, "", "", false), ctx.Err()
		case <-ctx.Done():
			return guiupgrade.Result{}, ctx.Err()
		}
	}
	parent, cancel := context.WithCancel(f.ctx)
	defer cancel()
	returned := make(chan error, 1)
	caller.Go(func() { _, err := f.manager.RunGUIUpgrade(parent, request); returned <- err })
	select {
	case <-entered:
	case <-f.ctx.Done():
		t.Fatal("child not entered")
	}
	cancel()
	if err := <-returned; !errors.Is(err, guiupgrade.ErrUnknown) || !errors.Is(err, context.Canceled) {
		t.Fatalf("parent cancellation lost uncertainty or its cause: %v", err)
	}
	if !runner.registry.Running() {
		t.Fatal("observation cancellation stopped the accepted GUI child")
	}
	releaseOnce.Do(func() { close(release) })
	runner.wg.Wait()
	result, err := f.manager.RunGUIUpgrade(f.ctx, request)
	if err != nil || result.ExitCode != 0 || runner.registry.Starts() != 1 {
		t.Fatalf("lost reply was relaunched or could not be observed: starts=%d err=%v", runner.registry.Starts(), err)
	}
}

func TestGUIUpgradePrivateRequestRejectsMismatchedOrUnsafeFile(t *testing.T) {
	for _, kind := range []string{"mode", "symlink", "unknown field", "root pin", "locator"} {
		t.Run(kind, func(t *testing.T) {
			f, _, request := newGUIUpgradeTest(t)
			var saved guiupgrade.Request
			if err := f.manager.WithProfileLock(f.ctx, func() error { var err error; saved, _, err = f.manager.prepareGUIUpgrade(f.ctx, request); return err }); err != nil {
				t.Fatal(err)
			}
			path := f.manager.slot.File(saved, "request.json")
			slotfixture.MutateRequest(t, kind, path, saved)
			locator := path
			if kind == "locator" {
				locator = filepath.Join(filepath.Dir(path), "other.json")
			}
			if _, err := guilocator.Read(locator, saved.Profile); err == nil {
				t.Fatal("unsafe private request accepted")
			}
		})
	}
}

func TestGUIUpgradePendingSeedSurvivesUninstallAndExplicitReconciliation(t *testing.T) {
	f, runner, request := newGUIUpgradeTest(t)
	wantPATH := f.manager.config.Path
	operation := "upgrade-v1:" + strings.Repeat("a", 32)
	var first guiupgrade.Request
	runner.child = func(ctx context.Context, r guiupgrade.Request) (guiupgrade.Result, error) {
		if r.ExpectedOperation == "" {
			first = r
			_, err := f.manager.Uninstall(ctx)
			return upgradefixture.Reply(r, 3, operation, "migrating", true), err
		}
		if r.ExpectedOperation != operation || r.RuntimePATH != wantPATH || r.PATHSource != "prior_receipt" || !r.Deadline.After(first.Deadline) {
			return guiupgrade.Result{}, errors.New("explicit reconciliation lost exact seed or new caller deadline")
		}
		return upgradefixture.Reply(r, 0, operation, "complete", false), nil
	}
	short, cancel := context.WithTimeout(t.Context(), hanglimit.Duration/2)
	defer cancel()
	result, err := f.manager.RunGUIUpgrade(short, request)
	if err != nil || !result.Pending || result.OperationID != operation {
		t.Fatalf("pending exact operation was lost: %+v %v", result, err)
	}
	runner.wg.Wait()
	f.manager.config.Path = "/different/ambient"
	result, err = f.manager.RunGUIUpgrade(f.ctx, request)
	if err != nil || result.Pending || result.OperationID != operation || runner.registry.Starts() != 2 || result.Invocation == first.Invocation {
		t.Fatalf("explicit same-A reconciliation failed: %+v starts=%d err=%v", result, runner.registry.Starts(), err)
	}
	if _, err = os.Lstat(f.manager.slot.Record(first.Invocation)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("joined old attempt not retired after durable new seed: %v", err)
	}
}

func TestGUIUpgradeCompletedInvocationAllowsNextExplicitInstallation(t *testing.T) {
	f, runner, request := newGUIUpgradeTest(t)
	first, err := f.manager.RunGUIUpgrade(f.ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	request.Executable, err = verifiedexec.LocatePath("/usr/bin/false")
	if err != nil {
		t.Fatal(err)
	}
	next, err := f.manager.RunGUIUpgrade(f.ctx, request)
	if err != nil || runner.registry.Starts() != 2 || next.Invocation == first.Invocation {
		t.Fatalf("completed old invocation prevented a new explicit installation: starts=%d err=%v", runner.registry.Starts(), err)
	}
}

func TestGUIUpgradeUnknownAttemptNeverBootstrapsAgainOrChangesTarget(t *testing.T) {
	f, runner, request := newGUIUpgradeTest(t)
	var staged guiupgrade.Request
	err := f.manager.WithProfileLock(f.ctx, func() error {
		var prepareErr error
		staged, _, prepareErr = f.manager.prepareGUIUpgrade(f.ctx, request)
		return prepareErr
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.manager.RunGUIUpgrade(f.ctx, request); !errors.Is(err, guiupgrade.ErrUnknown) || runner.registry.Starts() != 0 {
		t.Fatalf("uncertain attempted launch was repeated: starts=%d err=%v", runner.registry.Starts(), err)
	}
	request.Executable, err = verifiedexec.LocatePath("/usr/bin/false")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.manager.RunGUIUpgrade(f.ctx, request); !errors.Is(err, task.ErrRequestConflict) || runner.registry.Starts() != 0 {
		t.Fatalf("unknown attempt was silently retargeted: %v", err)
	}
	active, found, err := f.manager.slot.Active()
	if err != nil || !found || active != staged {
		t.Fatal("unknown request/target was not retained")
	}
}

func TestGUIUpgradeMaintenancePendingRolloverCrashRetainsNormalIntent(t *testing.T) {
	for _, afterPointer := range []bool{false, true} {
		t.Run(fmt.Sprint(afterPointer), func(t *testing.T) { testGUIMaintenancePendingRollover(t, afterPointer) })
	}
}

func testGUIMaintenancePendingRollover(t *testing.T, afterPointer bool) {
	t.Helper()

	f, runner, request := newGUIUpgradeTest(t)
	runner.child = func(_ context.Context, r guiupgrade.Request) (guiupgrade.Result, error) {
		return upgradefixture.MaintenancePending(r)
	}
	if _, err := f.manager.RunGUIUpgrade(f.ctx, request); err != nil {
		t.Fatal(err)
	}
	old, _, err := f.manager.slot.Active()
	if err != nil {
		t.Fatal(err)
	}
	if err = f.manager.WithProfileLock(f.ctx, func() error { slotfixture.ReconciliationCrash(t, f.manager.slot, old, "", afterPointer); return nil }); err != nil {
		t.Fatal(err)
	}
	runner.child = nil
	result, err := f.manager.RunGUIUpgrade(f.ctx, request)
	if err != nil || result.ExitCode != 0 || runner.registry.Starts() != 2 {
		t.Fatalf("normal pending seed stranded after rollover: after_pointer=%t starts=%d err=%v", afterPointer, runner.registry.Starts(), err)
	}
	active, found, err := f.manager.slot.Active()
	if err != nil || !found || active.ExpectedOperation != "" || active.NoNewNativeOperation || active.SavedSource != old.SavedSource || active.RuntimePATH != old.RuntimePATH {
		t.Fatalf("rollover changed normal authority/source/PATH: %v", err)
	}
}

func TestGUIUpgradeUnpublishedActiveReferenceCleanupPreservesPendingSeed(t *testing.T) {
	for _, kind := range []string{"partial", "mode", "symlink", "hardlink"} {
		t.Run(kind, func(t *testing.T) { testGUIUnpublishedReference(t, kind) })
	}
}

func testGUIUnpublishedReference(t *testing.T, kind string) {
	t.Helper()
	f, runner, request := newGUIUpgradeTest(t)
	operation := "upgrade-v1:" + strings.Repeat("a", 32)
	runner.child = func(_ context.Context, r guiupgrade.Request) (guiupgrade.Result, error) {
		return upgradefixture.Reply(r, 3, operation, "migrating", true), nil
	}
	if _, err := f.manager.RunGUIUpgrade(f.ctx, request); err != nil {
		t.Fatal(err)
	}
	before, found, err := f.manager.slot.Active()
	if err != nil || !found {
		t.Fatal(err)
	}
	temporary := filepath.Join(f.manager.slot.Path(), ".publish-"+strings.Repeat("d", 32))
	slotfixture.StagingFault(t, kind, temporary)
	err = f.manager.WithProfileLock(f.ctx, f.manager.slot.CleanStaging)
	if kind == "partial" {
		if err != nil {
			t.Fatalf("never-launchable partial publication permanently fenced recovery: %v", err)
		}
		if _, statErr := os.Lstat(temporary); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatal("partial staging file retained")
		}
	} else if !errors.Is(err, guiupgrade.ErrRecord) {
		t.Fatalf("unsafe publication entry accepted: %v", err)
	}
	slotfixture.AssertSeed(t, f.manager.slot, before, operation, runner.registry.Starts())
}

func newGUIPrintFailureFixture(t *testing.T, withResult bool) (*serviceFixture, *guiTestRunner, guiupgrade.Request) {
	t.Helper()
	f, runner, request := newGUIUpgradeTest(t)
	if withResult {
		if _, err := f.manager.RunGUIUpgrade(f.ctx, request); err != nil {
			t.Fatal(err)
		}
		active, _, err := f.manager.slot.Active()
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"cleaned", "joined"} {
			if err = os.Remove(f.manager.slot.File(active, name)); err != nil {
				t.Fatal(err)
			}
		}
	} else {
		if err := f.manager.WithProfileLock(f.ctx, func() error { _, _, err := f.manager.prepareGUIUpgrade(f.ctx, request); return err }); err != nil {
			t.Fatal(err)
		}
	}
	return f, runner, request
}
