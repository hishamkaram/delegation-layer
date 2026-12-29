package launchcheck_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/execution/expiry"
	"github.com/hishamkaram/delegation-layer/internal/execution/internal/budgetctx"
	"github.com/hishamkaram/delegation-layer/internal/execution/outcome"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/clockfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/runfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/stopfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/tracefixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/launchstamp"
	"github.com/hishamkaram/delegation-layer/internal/task/startedrecord"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestPreflightRefusalSealsStartFailedWithoutLaunching(t *testing.T) {
	td, permit, plan, _ := runfixture.Task(t, "echo")
	events := &tracefixture.Log{}
	injected := errors.New("compiled profile changed before launch")
	preflightCalls, startCalls := 0, 0

	result := execution.Run(td, permit, plan, execution.Options{
		Preflight: func(execution.PreflightScope) error {
			preflightCalls++
			events.Add("preflight")
			return injected
		},
		Hooks: execution.Hooks{
			Event: events.Add,
			Start: func(*exec.Cmd) error {
				startCalls++
				events.Add("start-hook")
				return errors.New("unexpected provider launch")
			},
		},
	})
	runfixture.Require(t, errors.Join(result.Error, result.CleanupError, result.ReceiptError, result.StopError))
	if result.Outcome == nil || result.Outcome.Verdict != task.VerdictRejected {
		t.Fatalf("preflight refusal was not published as a rejection: %+v", result)
	}
	if preflightCalls != 1 || startCalls != 0 {
		t.Fatalf("preflight=%d start=%d, want one preflight and no launch", preflightCalls, startCalls)
	}
	if got := string(runfixture.Payload(t, td, result.Outcome)); got != "start_failed: "+injected.Error() {
		t.Fatalf("wrong refusal payload: %q", got)
	}
	inspection, err := td.Inspect()
	runfixture.Require(t, err)
	if !inspection.StartExists || !inspection.SealExists || !inspection.OutcomeExists || inspection.StartedExists {
		t.Fatalf("preflight refusal left incomplete authority: %+v", inspection)
	}
	eventsSnapshot := events.Snapshot()
	tracefixture.Order(t, eventsSnapshot, "start-entry", "preflight")
	tracefixture.Order(t, eventsSnapshot, "preflight", "start-failed")

	replayed, cleanupErr, collectErr := td.Collect(plan.Predicate)
	runfixture.Require(t, errors.Join(cleanupErr, collectErr))
	if replayed == nil || replayed.Verdict != result.Outcome.Verdict {
		t.Fatalf("sealed refusal did not replay: %+v", replayed)
	}
	if !bytes.Equal(runfixture.Payload(t, td, replayed), runfixture.Payload(t, td, result.Outcome)) {
		t.Fatal("replayed refusal payload changed")
	}
}

func TestPreflightPassesBeforeExactlyOneLaunch(t *testing.T) {
	td, permit, plan, _ := runfixture.Task(t, "echo")
	events := &tracefixture.Log{}
	preflightCalls, startCalls := 0, 0

	result := execution.Run(td, permit, plan, execution.Options{
		Preflight: func(execution.PreflightScope) error {
			preflightCalls++
			events.Add("preflight")
			return nil
		},
		Hooks: execution.Hooks{
			Event: events.Add,
			Start: func(cmd *exec.Cmd) error {
				startCalls++
				events.Add("start-hook")
				return cmd.Start()
			},
		},
	})
	runfixture.AssertSuccess(t, result)
	if preflightCalls != 1 || startCalls != 1 {
		t.Fatalf("preflight=%d start=%d, want one each", preflightCalls, startCalls)
	}
	eventsSnapshot := events.Snapshot()
	tracefixture.Order(t, eventsSnapshot, "start-entry", "preflight")
	tracefixture.Order(t, eventsSnapshot, "preflight", "start-hook")
	tracefixture.Order(t, eventsSnapshot, "preflight", "start-authorized")
	tracefixture.Order(t, eventsSnapshot, "start-authorized", "start-hook")
	tracefixture.Order(t, eventsSnapshot, "start-hook", "started")
}

func TestPreflightPlanRefreshesLaunchBeforeExactlyOneStart(t *testing.T) {
	td, permit, plan, _ := runfixture.Task(t, "echo")
	refreshed := plan
	refreshed.Environment = append([]string{}, plan.Environment...)
	refreshed.Environment = append(refreshed.Environment, "DELEGATE_REFRESHED_PLAN=1")
	seenRefreshedPlan := false
	result := execution.Run(td, permit, plan, execution.Options{
		PreflightPlan: func(execution.PreflightScope, execution.Plan) (execution.Plan, error) {
			return refreshed, nil
		},
		Hooks: execution.Hooks{Start: func(cmd *exec.Cmd) error {
			for _, value := range cmd.Env {
				if value == "DELEGATE_REFRESHED_PLAN=1" {
					seenRefreshedPlan = true
				}
			}
			return cmd.Start()
		}},
	})
	runfixture.AssertSuccess(t, result)
	if !seenRefreshedPlan {
		t.Fatal("provider was launched with the preflight plan instead of the refreshed plan")
	}
}

func TestPreflightPlanRebindsExplicitEmptyEnvironment(t *testing.T) {
	td, permit, plan, _ := runfixture.Task(t, "echo")
	plan.Environment = nil
	refreshed := plan
	refreshed.Environment = []string{}
	observedExplicitEmpty := false
	injected := errors.New("stop after environment binding check")
	result := execution.Run(td, permit, plan, execution.Options{
		PreflightPlan: func(execution.PreflightScope, execution.Plan) (execution.Plan, error) {
			return refreshed, nil
		},
		Hooks: execution.Hooks{Start: func(cmd *exec.Cmd) error {
			observedExplicitEmpty = cmd.Env != nil && len(cmd.Env) == 0
			return injected
		}},
	})
	runfixture.Require(t, errors.Join(result.Error, result.CleanupError, result.ReceiptError, result.StopError))
	if !observedExplicitEmpty {
		t.Fatal("preflight refresh reused an inherited environment instead of rebinding the explicit empty environment")
	}
}

func TestPreflightPlanRefreshesExecutableIdentityBeforeStart(t *testing.T) {
	td, permit, plan, _ := runfixture.Task(t, "echo")
	replacementDir := t.TempDir()
	replacement := filepath.Join(replacementDir, "provider")
	runfixture.Require(t, os.WriteFile(replacement, []byte("#!/bin/sh\nexec /bin/cat\n"), 0o700))
	refreshed := plan
	refreshed.Executable = replacement
	refreshed.ProviderRuntime = launchstamp.ProviderRuntimeIdentity{Executable: replacement, Version: "provider-refresh-v2"}
	startedExecutable := ""
	result := execution.Run(td, permit, plan, execution.Options{
		PreflightPlan: func(execution.PreflightScope, execution.Plan) (execution.Plan, error) {
			return refreshed, nil
		},
		Hooks: execution.Hooks{Start: func(cmd *exec.Cmd) error {
			startedExecutable = cmd.Args[0]
			return cmd.Start()
		}},
	})
	runfixture.AssertSuccess(t, result)
	if startedExecutable != replacement {
		t.Fatalf("provider started with %q, want refreshed executable %q", startedExecutable, replacement)
	}
	startedData, err := os.ReadFile(filepath.Join(td.Dir, "provider.started.json"))
	runfixture.Require(t, err)
	var started startedrecord.ProviderStartedRecord
	runfixture.Require(t, controlrecord.DecodeStrict(startedData, &started))
	if started.ProviderExecutable != replacement || started.ProviderVersion != "provider-refresh-v2" || started.ProviderSHA256 != refreshed.ExecutableSHA256 {
		t.Fatalf("provider.started.json did not record refreshed identity: %+v", started)
	}
	sealData, err := os.ReadFile(filepath.Join(td.Dir, "provider.exit"))
	runfixture.Require(t, err)
	var seal exitrecord.ProviderExitRecord
	runfixture.Require(t, controlrecord.DecodeStrict(sealData, &seal))
	if seal.ProviderExecutable != replacement || seal.ProviderVersion != "provider-refresh-v2" || seal.ProviderSHA256 != refreshed.ExecutableSHA256 {
		t.Fatalf("provider.exit did not record refreshed identity: %+v", seal)
	}
}

func TestPreflightPlanBindRefusalSealsAdmittedPlan(t *testing.T) {
	td, permit, plan, _ := runfixture.Task(t, "echo")
	refreshed := plan
	refreshed.Predicate = plan.Predicate
	refreshed.Predicate.Adapter = "fixture:changed"
	result := execution.Run(td, permit, plan, execution.Options{
		PreflightPlan: func(execution.PreflightScope, execution.Plan) (execution.Plan, error) {
			return refreshed, nil
		},
	})
	runfixture.Require(t, errors.Join(result.Error, result.CleanupError, result.ReceiptError, result.StopError))
	if result.Outcome == nil || result.Outcome.Verdict != task.VerdictRejected {
		t.Fatalf("bind refusal did not publish a rejection: %+v", result)
	}
	inspection, err := td.Inspect()
	runfixture.Require(t, err)
	if !inspection.SealExists || !inspection.OutcomeExists || inspection.StartedExists {
		t.Fatalf("bind refusal left incomplete terminal evidence: %+v", inspection)
	}
}

func TestPreflightPlanReplacesHistoricalProviderVersion(t *testing.T) {
	td, permit, plan, _ := runfixture.Task(t, "echo")
	plan.ProviderRuntime = launchstamp.ProviderRuntimeIdentity{
		Executable: plan.Executable,
		Version:    strings.Repeat("legacy-provider-version ", 256),
		SHA256:     plan.ExecutableSHA256,
	}
	refreshed := plan
	refreshed.ProviderRuntime.Version = "provider-refresh-v2"
	result := execution.Run(td, permit, plan, execution.Options{
		PreflightPlan: func(execution.PreflightScope, execution.Plan) (execution.Plan, error) {
			return refreshed, nil
		},
		Hooks: execution.Hooks{Start: func(cmd *exec.Cmd) error { return cmd.Start() }},
	})
	runfixture.AssertSuccess(t, result)
	startedData, err := os.ReadFile(filepath.Join(td.Dir, "provider.started.json"))
	runfixture.Require(t, err)
	var started startedrecord.ProviderStartedRecord
	runfixture.Require(t, controlrecord.DecodeStrict(startedData, &started))
	if started.ProviderVersion != refreshed.ProviderRuntime.Version {
		t.Fatalf("provider.started.json retained historical version: %q", started.ProviderVersion)
	}
}

func TestPreflightPlanAcceptsLargeUnchangedProviderVersion(t *testing.T) {
	td, permit, plan, _ := runfixture.Task(t, "echo")
	plan.ProviderRuntime = launchstamp.ProviderRuntimeIdentity{
		Executable: plan.Executable,
		Version:    strings.Repeat("legacy-provider-version ", 256),
		SHA256:     plan.ExecutableSHA256,
	}
	result := execution.Run(td, permit, plan, execution.Options{
		PreflightPlan: func(execution.PreflightScope, execution.Plan) (execution.Plan, error) {
			return plan, nil
		},
		Hooks: execution.Hooks{Start: func(cmd *exec.Cmd) error { return cmd.Start() }},
	})
	runfixture.AssertSuccess(t, result)
	startedData, err := os.ReadFile(filepath.Join(td.Dir, "provider.started.json"))
	runfixture.Require(t, err)
	var started startedrecord.ProviderStartedRecord
	runfixture.Require(t, controlrecord.DecodeStrict(startedData, &started))
	if started.ProviderVersion != plan.ProviderRuntime.Version {
		t.Fatalf("provider.started.json changed large version: %q", started.ProviderVersion)
	}
}

func TestPreflightPlanRejectsUnrecordableProviderVersionBeforeStart(t *testing.T) {
	td, permit, plan, _ := runfixture.Task(t, "echo")
	plan.ProviderRuntime = launchstamp.ProviderRuntimeIdentity{
		Executable: plan.Executable,
		Version:    strings.Repeat("v", launchstamp.MaxProviderRuntimeEvidenceVersionBytes+1),
		SHA256:     plan.ExecutableSHA256,
	}
	startCalls := 0
	result := execution.Run(td, permit, plan, execution.Options{
		PreflightPlan: func(execution.PreflightScope, execution.Plan) (execution.Plan, error) {
			return plan, nil
		},
		Hooks: execution.Hooks{Start: func(*exec.Cmd) error {
			startCalls++
			return errors.New("unexpected provider launch")
		}},
	})
	runfixture.Require(t, errors.Join(result.Error, result.CleanupError, result.ReceiptError, result.StopError))
	if startCalls != 0 {
		t.Fatalf("unrecordable provider version launched the provider %d times", startCalls)
	}
	if result.Outcome == nil || result.Outcome.Verdict != task.VerdictRejected {
		t.Fatalf("unrecordable provider version was not rejected before launch: %+v", result)
	}
}

func TestPreflightRefusalDoesNotSealHistoricalProviderIdentity(t *testing.T) {
	td, permit, plan, _ := runfixture.Task(t, "echo")
	plan.ProviderRuntime = launchstamp.ProviderRuntimeIdentity{
		Executable: plan.Executable,
		Version:    strings.Repeat("legacy-provider-version ", 256),
		SHA256:     plan.ExecutableSHA256,
	}
	injected := errors.New("provider capability changed before launch")
	result := execution.Run(td, permit, plan, execution.Options{
		PreflightPlan: func(execution.PreflightScope, execution.Plan) (execution.Plan, error) {
			return execution.Plan{}, injected
		},
	})
	runfixture.Require(t, errors.Join(result.Error, result.CleanupError, result.ReceiptError, result.StopError))
	if result.Outcome == nil || result.Outcome.Verdict != task.VerdictRejected {
		t.Fatalf("preflight refusal was not published as a rejection: %+v", result)
	}
	if got := string(runfixture.Payload(t, td, result.Outcome)); got != "start_failed: "+injected.Error() {
		t.Fatalf("wrong refusal payload: %q", got)
	}
	sealData, err := os.ReadFile(filepath.Join(td.Dir, "provider.exit"))
	runfixture.Require(t, err)
	var seal exitrecord.ProviderExitRecord
	runfixture.Require(t, controlrecord.DecodeStrict(sealData, &seal))
	if seal.ProviderExecutable != "" || seal.ProviderVersion != "" || seal.ProviderSHA256 != "" {
		t.Fatalf("preflight refusal sealed an unlaunched provider identity: %+v", seal)
	}
}

func TestTimerExpiryDuringSuccessfulPreflightCannotLaunch(t *testing.T) {
	td, permit, plan, _ := runfixture.Task(t, "echo")
	clock := clockfixture.NewManual()
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	deadlineObserved := make(chan struct{})
	var observed sync.Once
	preparations := 0
	startCalls := 0
	events := &tracefixture.Log{}
	resultCh := make(chan outcome.Result, 1)
	options := execution.Options{
		Clock: clock,
		Stopper: stopfixture.Observe(func(context.Context, time.Time) error {
			preparations++
			return nil
		}),
		Preflight: func(execution.PreflightScope) error {
			close(entered)
			<-release
			return nil
		},
		Hooks: execution.Hooks{
			Event: func(name string) {
				events.Add(name)
				if name == "deadline-observed" {
					observed.Do(func() { close(deadlineObserved) })
				}
			},
			Start: func(*exec.Cmd) error {
				startCalls++
				return errors.New("unexpected provider launch")
			},
		},
	}
	done := make(chan struct{})
	t.Cleanup(func() {
		unblock()
		select {
		case <-done:
		case <-time.After(hanglimit.Duration):
			t.Error("preflight runner did not join after release")
		}
	})
	go func() { defer close(done); resultCh <- execution.Run(td, permit, plan, options) }()
	select {
	case <-entered:
	case result := <-resultCh:
		t.Fatalf("runner returned before preflight: %+v", result)
	case <-time.After(hanglimit.Duration):
		t.Fatal("runner did not reach preflight")
	}
	clock.Tick(time.Minute)
	select {
	case <-deadlineObserved:
	case <-time.After(hanglimit.Duration):
		t.Fatal("timer expiry was not observed during preflight")
	}
	unblock()
	result := <-resultCh
	runfixture.Require(t, errors.Join(result.Error, result.CleanupError, result.ReceiptError, result.StopError))
	if result.Outcome == nil || result.Outcome.Verdict != task.VerdictRejected {
		t.Fatalf("expired preflight was not sealed as a refusal: %+v", result)
	}
	if startCalls != 0 || preparations != 1 {
		t.Fatalf("start=%d preparations=%d, want zero starts and one preparation", startCalls, preparations)
	}
	if _, err := td.PrepareStart(0); !errors.Is(err, task.ErrAlreadyStarted) {
		t.Fatalf("expired preflight released start authority: %v", err)
	}
}

func TestClockExpiryBeforeTimerObservationCannotLaunch(t *testing.T) {
	td, permit, plan, _ := runfixture.Task(t, "echo")
	clock := clockfixture.NewAdvancing()
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	preparations := make(chan struct{}, 1)
	requests := make(chan struct{}, 1)
	startCalls := 0
	options := execution.Options{
		Clock: clock,
		Stopper: stopfixture.Prepare(func(time.Time) (expiry.BudgetRequest, error) {
			preparations <- struct{}{}
			return func(context.Context) error {
				requests <- struct{}{}
				return nil
			}, nil
		}),
		Preflight: func(execution.PreflightScope) error {
			close(entered)
			<-release
			return nil
		},
		Hooks: execution.Hooks{Start: func(*exec.Cmd) error {
			startCalls++
			return errors.New("unexpected provider launch")
		}},
	}
	resultCh := make(chan outcome.Result, 1)
	done := make(chan struct{})
	t.Cleanup(func() {
		unblock()
		select {
		case <-done:
		case <-time.After(hanglimit.Duration):
			t.Error("preflight runner did not join after release")
		}
	})
	go func() { defer close(done); resultCh <- execution.Run(td, permit, plan, options) }()
	select {
	case <-entered:
	case result := <-resultCh:
		t.Fatalf("runner returned before preflight: %+v", result)
	case <-time.After(hanglimit.Duration):
		t.Fatal("runner did not reach preflight")
	}
	clock.Advance(time.Minute)
	unblock()
	result := <-resultCh
	runfixture.Require(t, errors.Join(result.Error, result.CleanupError, result.ReceiptError, result.StopError))
	if result.Outcome == nil || result.Outcome.Verdict != task.VerdictRejected {
		t.Fatalf("clock-expired preflight was not sealed as a refusal: %+v", result)
	}
	if startCalls != 0 {
		t.Fatalf("clock expiry authorized a provider launch: %d", startCalls)
	}
	select {
	case <-preparations:
	default:
		t.Fatal("clock expiry did not prepare a budget request")
	}
	select {
	case <-requests:
	default:
		t.Fatal("clock expiry did not run the prepared budget request")
	}
}

func TestPrestartRefusalIsIndependentOfStopPreparationFailure(t *testing.T) {
	td, permit, plan, _ := runfixture.Task(t, "echo")
	clock := clockfixture.NewAdvancing()
	failure := errors.New("stop intent durability failed")
	starts, preparations := 0, 0
	result := execution.Run(td, permit, plan, execution.Options{
		Clock:     clock,
		Preflight: func(execution.PreflightScope) error { clock.Advance(time.Minute); return nil },
		Stopper:   stopfixture.Prepare(func(time.Time) (expiry.BudgetRequest, error) { preparations++; return nil, failure }),
		Hooks:     execution.Hooks{Start: func(*exec.Cmd) error { starts++; return errors.New("unexpected provider launch") }},
	})
	runfixture.Require(t, errors.Join(result.Error, result.CleanupError, result.ReceiptError))
	if !errors.Is(result.StopError, failure) {
		t.Fatalf("stop failure was lost: %v", result.StopError)
	}
	if starts != 0 || preparations != 1 {
		t.Fatalf("starts=%d preparations=%d", starts, preparations)
	}
	if result.Outcome == nil || result.Outcome.Verdict != task.VerdictRejected {
		t.Fatal("definite prestart refusal lost its independent rejection")
	}
	inspection, err := td.Inspect()
	runfixture.Require(t, err)
	if inspection.StartedExists || !inspection.SealExists {
		t.Fatal("refusal fabricated a successful start or lost no-start evidence")
	}
	if got := string(runfixture.Payload(t, td, result.Outcome)); got != "start_failed: "+budgetctx.ErrExpiredBeforeStart.Error() {
		t.Fatalf("stop failure supplied terminal authority: %q", got)
	}
}
