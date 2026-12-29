package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/queuewindow"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"
	"github.com/hishamkaram/delegation-layer/internal/app/runnerobservation"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/runnerqueue"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/queuereconcile"
	taskreceiptwait "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/receiptwait"
	tasksuperroute "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/deadlinefixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

func TestScopedDependenciesSelectsRecordedEmptyEnvironment(t *testing.T) {
	const key = "DELEGATE_RECORDED_EMPTY_ENV_TEST"
	t.Setenv(key, "ambient")
	caller := Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment()
	scoped, err := scopedDependencies(caller, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if scoped.Environment == nil || len(scoped.Environment) != 0 {
		t.Fatalf("recorded empty environment selected %#v", scoped.Environment)
	}
	if !slices.Contains(caller.Environment, key+"=ambient") {
		t.Fatal("selection changed the captured caller scope")
	}
	if got := os.Getenv(key); got != "ambient" {
		t.Fatalf("selection changed the process environment: %q", got)
	}
	legacy, err := scopedDependencies(caller, []string{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(legacy.Environment, caller.Environment) {
		t.Fatal("an unrecorded empty environment did not keep the caller scope")
	}
}

const runnerScopeMarker = "DELEGATE_APP_SCOPE_MARKER"

// runnerScopeProbe reports only the synthetic marker and PWD. Its absolute
// interpreter needs no PATH, so an empty selected scope still launches.
const runnerScopeProbe = "#!/bin/sh\nprintf 'marker=%s\\npwd=%s\\n' \"${" + runnerScopeMarker + "-unset}\" \"${PWD-unset}\"\n"

func TestRunRunnerNilPlanEnvironmentUsesSelectedLaunchScope(t *testing.T) {
	t.Setenv(runnerScopeMarker, "ambient")
	caller := []string{runnerScopeMarker + "=caller", "PATH=/usr/bin:/bin"}
	tests := []struct {
		name    string
		options runnerRefreshOptions
		plan    []string
		want    string
		// legacyPWD marks the unrecorded launch whose inherited caller scope
		// must still place PWD at the admitted working directory.
		legacyPWD bool
	}{
		{name: "recorded nil", options: runnerRefreshOptions{EnvironmentRecorded: true}, want: "unset"},
		{name: "recorded empty", options: runnerRefreshOptions{Environment: []string{}, EnvironmentRecorded: true}, want: "unset"},
		{name: "legacy unrecorded", options: runnerRefreshOptions{}, want: "caller", legacyPWD: true},
		{name: "explicit empty plan", options: runnerRefreshOptions{}, plan: []string{}, want: "unset"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			test.options.ProviderScript = runnerScopeProbe
			payload, cwd := runRunnerScopeProbe(t, test.options, test.plan, caller)
			if !strings.Contains(payload, "marker="+test.want+"\n") {
				t.Fatalf("provider marker = %q, want %q", payload, test.want)
			}
			if test.legacyPWD && !strings.Contains(payload, "pwd="+cwd+"\n") {
				t.Fatalf("legacy launch lost PWD %q: %q", cwd, payload)
			}
			if os.Getenv(runnerScopeMarker) != "ambient" {
				t.Fatal("runner changed the process environment")
			}
		})
	}
}

// runRunnerScopeProbe runs one admitted probe task through the runner with an
// explicit caller scope and returns the committed provider payload and the
// admitted working directory.
func runRunnerScopeProbe(t *testing.T, options runnerRefreshOptions, plan, caller []string) (string, string) {
	t.Helper()
	fixture := newRunnerRefreshFixtureWith(t, options)
	defer fixture.close(t)
	recordRunnerSupervisorReceipt(t, fixture, 7)
	deps := Dependencies{
		ResourceChecker: resourcecheck.Clear(),
		Environment:     caller,
		PrepareProfile: func(taskspec.TaskRecord) (PreparedProfile, error) {
			profile := fixture.profile()
			profile.Plan.Environment = plan
			return profile, nil
		},
		SupervisorOptions: pueue.Options{Environment: fixture.environment},
	}
	result := runRunner(runnerargs.Values{Root: fixture.store.Root, TaskID: fixture.req.TaskID}, deps)
	if result.err != nil || result.code != 0 || result.response.Outcome == nil || result.response.Publication != task.PublicationCommitted.String() {
		t.Fatalf("probe runner did not commit: %+v", result)
	}
	inspection, err := fixture.td.Inspect()
	if err != nil || !inspection.StartedExists || !inspection.SealExists {
		t.Fatalf("probe launch evidence = %+v, %v", inspection, err)
	}
	return readRunnerPayload(t, fixture, result.response.Outcome), fixture.req.CanonicalCwd
}

func readRunnerPayload(t *testing.T, fixture *runnerRefreshFixture, outcome *taskoutcome.OutcomeRecord) string {
	t.Helper()
	reader, err := fixture.td.OpenPayload(outcome)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(reader)
	if closeErr := reader.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRunRunnerEnvShebangResolvesInterpreterFromSelectedScope(t *testing.T) {
	t.Setenv(runnerScopeMarker, "ambient")
	script := "#!/usr/bin/env sh\nprintf 'marker=%s\\n' \"${" + runnerScopeMarker + "-unset}\"\n"
	caller := []string{runnerScopeMarker + "=caller", "PATH=/usr/bin:/bin"}
	payload, _ := runRunnerScopeProbe(t, runnerRefreshOptions{ProviderScript: script}, nil, caller)
	if !strings.Contains(payload, "marker=caller\n") {
		t.Fatalf("env-shebang provider marker = %q, want caller scope", payload)
	}

	payload, _ = runRunnerScopeProbe(t, runnerRefreshOptions{
		ProviderScript: script, Environment: []string{}, EnvironmentRecorded: true,
	}, nil, caller)
	if !strings.Contains(payload, "marker=unset\n") {
		t.Fatalf("recorded empty scope inherited a caller or ambient marker: %q", payload)
	}

	emptyPath := supervisorfixturepaths.CanonicalTempDir(t)
	selected := []string{"PATH=" + emptyPath}
	fixture := newRunnerRefreshFixtureWith(t, runnerRefreshOptions{
		ProviderScript: script, Environment: selected, EnvironmentRecorded: true,
	})
	defer fixture.close(t)
	recordRunnerSupervisorReceipt(t, fixture, 7)
	deps := Dependencies{
		ResourceChecker: resourcecheck.Clear(),
		Environment:     caller,
		PrepareProfile: func(taskspec.TaskRecord) (PreparedProfile, error) {
			profile := fixture.profile()
			profile.Plan.Environment = selected
			return profile, nil
		},
		SupervisorOptions: pueue.Options{Environment: fixture.environment},
	}
	result := runRunner(runnerargs.Values{Root: fixture.store.Root, TaskID: fixture.req.TaskID}, deps)
	if result.err != nil || result.code != 0 || result.response.Outcome == nil || result.response.Publication != task.PublicationRejected.String() {
		t.Fatalf("unusable selected PATH did not seal the provider refusal: %+v", result)
	}
	inspection, err := fixture.td.Inspect()
	if err != nil || !inspection.StartedExists || !inspection.SealExists {
		t.Fatalf("unusable selected PATH lost the launched provider evidence: %+v, %v", inspection, err)
	}
	if refusal := readRunnerPayload(t, fixture, result.response.Outcome); refusal != "provider_exit: 127" {
		t.Fatalf("unusable selected PATH refusal = %q", refusal)
	}
}

func TestReconcileRunnerUsesCallerObservationDeadline(t *testing.T) {
	fixture := newRunnerRefreshFixture(t)
	t.Cleanup(func() { fixture.close(t) })
	recordRunnerSupervisorReceipt(t, fixture, 7)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	deadline, hasDeadline := ctx.Deadline()
	if !hasDeadline {
		t.Fatal("runner fixture has no finite observation deadline")
	}
	call := startRunnerObservationTestCall(t, ctx, fixture)
	queuewindow.Wait(t, ctx, call.entered, "runner status completion gate")

	// A completed valid status is withheld at Pending.Done publication. The
	// ordinary control timeout must not truncate the runner's finite context.
	faultContext, cancelFault := context.WithTimeout(ctx, 2*queuewindow.ObservationTimeout)
	defer cancelFault()
	select {
	case <-call.done:
		t.Errorf("runner abandoned valid status before its caller deadline: %v", call.err)
	case <-faultContext.Done():
	}
	assertRunnerObservationTestReceipt(t, fixture, 7)
	call.release()
	queuewindow.Wait(t, ctx, call.done, "runner reconciliation")
	if call.err != nil || call.client == nil {
		t.Fatalf("delayed valid status prevented runner startup: client=%v err=%v", call.client, call.err)
	}
	if got, ok := ctx.Deadline(); !ok || !got.Equal(deadline) || ctx.Err() != nil {
		t.Fatalf("runner changed or exhausted its caller deadline: got=%v want=%v err=%v", got, deadline, ctx.Err())
	}
	assertRunnerObservationTestAdmitted(t, fixture, call)
}

func TestReconcileRunnerRetainsPendingAtCallerDeadline(t *testing.T) {
	fixture := newRunnerRefreshFixture(t)
	t.Cleanup(func() { fixture.close(t) })
	ctx, cancel := deadlinefixture.NewControllableDeadlineContext(t.Context(), 10*time.Second)
	defer cancel()
	call := startRunnerObservationTestCall(t, ctx, fixture)
	readyContext, cancelReady := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancelReady()
	queuewindow.Wait(t, readyContext, call.entered, "runner status completion gate")
	ctx.Expire()
	joinContext, cancelJoin := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancelJoin()
	queuewindow.Wait(t, joinContext, call.done, "expired runner reconciliation")

	var inFlight *pueue.InFlightError
	if !errors.Is(call.err, queueprotocol.ErrUnknown) || !errors.Is(call.err, queueprotocol.ErrInFlight) || !errors.As(call.err, &inFlight) || inFlight.Pending == nil {
		t.Fatalf("expired runner lost its uncertain command owner: %v", call.err)
	}
	if call.observation.Pending != inFlight.Pending || call.observation.Matched || call.client != nil {
		t.Fatalf("expired runner changed pending ownership or invented a match: observation=%+v client=%v", call.observation, call.client)
	}
	if call.response.Admission != task.AdmissionUnknown.String() || call.response.Pending == nil || call.response.Outcome != nil {
		t.Fatalf("unfinished runner observation invented authority: %+v", call.response)
	}
	if _, done := inFlight.Pending.Result(); done {
		t.Fatal("runner status completed before the fixture gate was released")
	}
	assertRunnerObservationTestNoReceipt(t, fixture)
	call.release()
	queuewindow.Wait(t, joinContext, inFlight.Pending.Done(), "owned runner status completion")
	queuewindow.AssertResult(t, inFlight.Pending)
	assertRunnerObservationTestNoReceipt(t, fixture)
}

func TestRunRunnerObservationExpiryNeverStartsProviderAfterLateStatus(t *testing.T) {
	fixture := newRunnerRefreshFixture(t)
	t.Cleanup(func() { fixture.close(t) })
	prepareRunnerObservationDeadlineTask(t, fixture)
	// On this clock the task budget runs out only once the runner is blocked on
	// its held status, never during the work that leads there.
	synctest.Test(t, func(t *testing.T) {
		call := newRunnerObservationTestCall()
		options := pueue.Options{
			Environment: fixture.environment, ObservationTimeout: queuewindow.ObservationTimeout,
			Observer: call.observe,
		}
		if pueue.PrivateControlTimeout(options) >= time.Duration(fixture.req.BudgetNanos) {
			t.Fatal("fixture task budget must own the runner's finite observation deadline")
		}
		var starts atomic.Int32
		providerStarted := make(chan struct{}, 1)
		deps := Dependencies{
			ResourceChecker:   resourcecheck.Clear(),
			PrepareProfile:    func(taskspec.TaskRecord) (PreparedProfile, error) { return fixture.profile(), nil },
			PredicateRegistry: predicate.Default,
			SupervisorOptions: options,
			ExecutionHooks: execution.Hooks{Start: func(*exec.Cmd) error {
				starts.Add(1)
				select {
				case providerStarted <- struct{}{}:
				default:
				}
				return errors.New("provider Start crossed expired runner observation")
			}},
		}
		var stdout, stderr bytes.Buffer
		var code int
		ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
		defer cancel()
		registerRunnerObservationTestCleanup(t, ctx, call)
		go func() {
			code = RunRunner([]string{"--root", fixture.store.Root, "--json", fixture.req.TaskID}, &stdout, &stderr, deps)
			close(call.done)
		}()
		queuewindow.Wait(t, ctx, call.entered, "public runner status gate")
		queuewindow.Wait(t, ctx, call.done, "public runner deadline")
		assertRunnerObservationTestExpiredResponse(t, fixture, code, stdout.Bytes(), stderr.Bytes())
		assertRunnerObservationTestNoProviderStart(t, fixture, starts.Load())

		// RunRunner has already returned. Releasing its still-owned status result
		// must not resume startup or create provider authority in the background.
		call.release()
		queuewindow.Wait(t, ctx, call.observerDone, "late public runner status")
		lateContext, cancelLate := context.WithTimeout(ctx, 2*queuewindow.ObservationTimeout)
		defer cancelLate()
		select {
		case <-providerStarted:
			t.Error("late status completion started a provider after RunRunner returned")
		case <-lateContext.Done():
		}
		assertRunnerObservationTestNoProviderStart(t, fixture, starts.Load())
	})
}

func TestRunRunnerUsesDurableReceiptWithoutSupervisorObservation(t *testing.T) {
	fixture := newRunnerRefreshFixture(t)
	t.Cleanup(func() { fixture.close(t) })
	recordRunnerSupervisorReceipt(t, fixture, 7)

	var supervisorCommands atomic.Int32
	var providerStarts atomic.Int32
	result := runRunner(runnerargs.Values{Root: fixture.store.Root, TaskID: fixture.req.TaskID, Supervised: true}, Dependencies{
		ResourceChecker:   resourcecheck.Clear(),
		PrepareProfile:    func(taskspec.TaskRecord) (PreparedProfile, error) { return fixture.profile(), nil },
		PredicateRegistry: predicate.Default,
		SupervisorOptions: pueue.Options{
			Environment: fixture.environment,
			Observer:    func(queueprotocol.CommandEvent) { supervisorCommands.Add(1) },
		},
		ExecutionHooks: execution.Hooks{Start: func(*exec.Cmd) error {
			providerStarts.Add(1)
			return errors.New("provider launch reached test guard")
		}},
	})
	if result.code != 0 || result.err != nil || result.response.Outcome == nil {
		t.Fatalf("receipt-backed runner did not reach its provider boundary: %+v", result)
	}
	if result.response.Admission != task.AdmissionAdmitted.String() || result.response.Liveness != task.LivenessRunning.String() {
		t.Fatalf("receipt-backed runner lost admission facts: %+v", result.response)
	}
	if got := supervisorCommands.Load(); got != 0 {
		t.Fatalf("already-running worker issued %d supervisor commands", got)
	}
	if got := providerStarts.Load(); got != 1 {
		t.Fatalf("receipt-backed runner crossed provider Start %d times", got)
	}
}

func TestSupervisedRunnerProvesLateReceiptBeforeAdmission(t *testing.T) {
	testRunnerLateReceipt(t, true, receiptDuringProfile)
}

func TestReconciledRunnerWithholdsUnprovenMatch(t *testing.T) {
	t.Run("before selection", func(t *testing.T) {
		testRunnerLateReceipt(t, false, receiptDuringProfile)
	})
	t.Run("during status", func(t *testing.T) {
		testRunnerLateReceipt(t, false, receiptDuringStatus)
	})
}

type runnerReceiptPhase int

const (
	receiptDuringProfile runnerReceiptPhase = iota
	receiptDuringStatus
)

// The initial inspection can prove the submission before the receipt exists.
// A receipt published during profile matching must prove before row selection.
// A later receipt must prove before the matched row can admit the runner.
func testRunnerLateReceipt(t *testing.T, supervised bool, phase runnerReceiptPhase) {
	t.Helper()
	fixture := newRunnerRefreshFixture(t)
	receipt := runnerSupervisorReceipt(t, fixture, 7)
	fault := prooffixture.Refuse("supervisor.ref.json")
	fixture.store.SetFaultInjector(fault)
	t.Cleanup(func() { fixture.store.SetFaultInjector(nil) })
	var publishErr error
	publish := sync.OnceFunc(func() { publishErr = fixture.td.RecordSupervisorReceipt(*receipt) })
	var starts, commands, statuses atomic.Int32
	deps := Dependencies{
		ResourceChecker: resourcecheck.Clear(),
		PrepareProfile: func(taskspec.TaskRecord) (PreparedProfile, error) {
			if phase == receiptDuringProfile {
				publish()
			}
			return fixture.profile(), nil
		},
		PredicateRegistry: predicate.Default,
		SupervisorOptions: pueue.Options{
			Environment: fixture.environment, WaitForPendingClose: true,
			Observer: func(event queueprotocol.CommandEvent) {
				commands.Add(1)
				if event.Stage == "completed" && slices.Contains(event.Argv, "status") {
					statuses.Add(1)
					// The status child has been reaped, but the snapshot
					// has not yet returned to the runner.
					if phase == receiptDuringStatus {
						publish()
					}
				}
			},
		},
		ExecutionHooks: execution.Hooks{Start: func(*exec.Cmd) error {
			starts.Add(1)
			return errors.New("provider launch reached test guard")
		}},
	}.withCapturedEnvironment()
	parsed := runnerargs.Values{Root: fixture.store.Root, TaskID: fixture.req.TaskID, Supervised: supervised}
	result := runPreparedRunner(controlresponse.New("delegate-run"), parsed, deps, parsed.Root, fixture.store, fixture.td, nil)
	if !errors.Is(publishErr, prooferr.ErrUncertainDurability) {
		t.Fatalf("late receipt publication did not reach its refused barrier: %v", publishErr)
	}
	if visible, err := fixture.td.ReadSupervisorReceipt(); err != nil || visible == nil || *visible != *receipt {
		t.Fatalf("passive receipt read lost the visible winner: %+v, %v", visible, err)
	}
	if fault.Refused() != 2 {
		t.Fatalf("refused %d barriers, want one publication and one acting proof", fault.Refused())
	}
	requireRunnerReceiptRefusal(t, fixture, result, starts.Load())
	checkObservation := func(wantStatuses int32) {
		t.Helper()
		if supervised && commands.Load() != 0 || statuses.Load() != wantStatuses {
			t.Fatalf("supervised=%t, commands=%d completed statuses=%d, want %d statuses", supervised, commands.Load(), statuses.Load(), wantStatuses)
		}
	}
	var wantStatuses int32
	if phase == receiptDuringStatus {
		wantStatuses = 1
	}
	checkObservation(wantStatuses)

	fixture.store.SetFaultInjector(nil)
	retry := runRunner(parsed, deps)
	if !supervised {
		wantStatuses++
	}
	checkObservation(wantStatuses)
	requireRunnerReceiptRetry(t, retry, starts.Load())
}

func requireRunnerReceiptRetry(t *testing.T, retry commandResult, starts int32) {
	t.Helper()
	if retry.code != 0 || retry.err != nil || retry.response.Admission != task.AdmissionAdmitted.String() ||
		retry.response.Liveness != task.LivenessRunning.String() || retry.response.Outcome == nil || starts != 1 {
		t.Fatalf("retry with the same receipt: code=%d err=%v admission=%s liveness=%s outcome=%t starts=%d",
			retry.code, retry.err, retry.response.Admission, retry.response.Liveness, retry.response.Outcome != nil, starts)
	}
}

func requireRunnerReceiptRefusal(t *testing.T, fixture *runnerRefreshFixture, result commandResult, starts int32) {
	t.Helper()
	if result.code != 1 || !errors.Is(result.err, prooferr.ErrUncertainDurability) ||
		result.response.Admission != task.AdmissionUnknown.String() || result.response.Supervisor != nil ||
		result.response.Liveness != task.LivenessUndetermined.String() || result.response.Outcome != nil || starts != 0 {
		t.Fatalf("unproven receipt: code=%d err=%v admission=%s liveness=%s supervisor=%v outcome=%t starts=%d",
			result.code, result.err, result.response.Admission, result.response.Liveness, result.response.Supervisor,
			result.response.Outcome != nil, starts)
	}
	if state, err := fixture.td.Inspect(); err != nil || state == nil || state.StartExists || state.StartedExists || state.SealExists || state.OutcomeExists {
		t.Fatalf("unproven receipt changed provider evidence: %+v, %v", state, err)
	}
}

func TestRunnerProofRefusalKeepsOnlyPassiveQueueIdentity(t *testing.T) {
	fixture := newRunnerRefreshFixture(t)
	recordRunnerSupervisorReceipt(t, fixture, 7)
	req, meta, spec, metaHash, err := fixture.td.PreparedIdentity()
	if err != nil {
		t.Fatal(err)
	}
	fault := prooffixture.Refuse("supervisor.ref.json")
	fixture.store.SetFaultInjector(fault)
	t.Cleanup(func() { fixture.store.SetFaultInjector(nil) })
	var passive projected.Observation
	row, err := queuereconcile.ReconcileStatusWithClient(t.Context(), fixture.store.Root, fixture.td, req, meta, spec, metaHash, fixture.supervisor, &passive)
	if err != nil || !row.Matched || row.NumericTaskID != 7 || passive.Admission != task.AdmissionAdmitted || fault.Refused() != 0 {
		t.Fatalf("passive row: %v id=%d admission=%s err=%v refused=%d", row.Matched, row.NumericTaskID, passive.Admission, err, fault.Refused())
	}

	response := controlresponse.New("delegate-run")
	options := pueue.Options{Environment: fixture.environment, WaitForPendingClose: true}
	client, row, err := runnerobservation.Reconcile(t.Context(), fixture.store.Root, &response, fixture.td, req, meta, observationSupervisorOptions(options, installation.ExecutableLookup{}, nil))
	if client != nil {
		t.Errorf("refused reconciliation returned a client: %v", client.Close())
	}
	if !errors.Is(err, prooferr.ErrUncertainDurability) || fault.Refused() != 1 || row != (queueobservation.Observation{}) {
		t.Fatalf("acting row: matched=%v id=%d err=%v refused=%d", row.Matched, row.NumericTaskID, err, fault.Refused())
	}
}

func TestResumeSupervisedRunnerWaitsForDurableReceipt(t *testing.T) {
	fixture := newRunnerRefreshFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)

	var result struct {
		client      *pueue.Client
		observation queueobservation.Observation
		err         error
	}
	started := make(chan struct{})
	done := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		<-done
		if result.client != nil {
			if err := result.client.CloseAfterPending(result.err); err != nil {
				t.Error(err)
			}
		}
	})
	go func() {
		defer close(done)
		close(started)
		response := controlresponse.New("run")
		result.client, result.observation, result.err = runnerobservation.Resume(ctx, &response, fixture.td, tasksuperroute.SupervisorOptions{Options: pueue.Options{Environment: fixture.environment}})
	}()
	<-started
	timer := time.NewTimer(2 * taskreceiptwait.RunnerReceiptPollInterval)
	select {
	case <-done:
		timer.Stop()
		t.Fatalf("runner invented admission before receipt publication: %+v", result)
	case <-timer.C:
	}
	recordRunnerSupervisorReceipt(t, fixture, 7)
	select {
	case <-done:
		if result.err != nil || result.client == nil || !result.observation.Matched || result.observation.State != queueprotocol.StateRunning || result.observation.NumericTaskID != 7 {
			t.Fatalf("published receipt did not release runner startup: %+v", result)
		}
	case <-ctx.Done():
		t.Fatalf("runner did not consume published receipt: %v", ctx.Err())
	}
}

func TestWaitRunnerSupervisorReceiptStopsAtCallerCancellation(t *testing.T) {
	fixture := newRunnerRefreshFixture(t)
	t.Cleanup(func() { fixture.close(t) })
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := taskreceiptwait.WaitRunnerSupervisorReceipt(ctx, fixture.td, time.Minute); !errors.Is(err, context.Canceled) || !errors.Is(err, queueprotocol.ErrUnknown) {
		t.Fatalf("missing receipt did not retain bounded uncertainty: %v", err)
	}
}

func TestRunRunnerRejectsMalformedSupervisorReceiptBeforeProviderStart(t *testing.T) {
	fixture := newRunnerRefreshFixture(t)
	t.Cleanup(func() { fixture.close(t) })
	if err := os.WriteFile(filepath.Join(fixture.td.Dir, "supervisor.ref.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var providerStarts atomic.Int32
	result := runRunner(runnerargs.Values{Root: fixture.store.Root, TaskID: fixture.req.TaskID, Supervised: true}, Dependencies{
		ResourceChecker:   resourcecheck.Clear(),
		PrepareProfile:    func(taskspec.TaskRecord) (PreparedProfile, error) { return fixture.profile(), nil },
		PredicateRegistry: predicate.Default,
		SupervisorOptions: pueue.Options{Environment: fixture.environment},
		ExecutionHooks: execution.Hooks{Start: func(*exec.Cmd) error {
			providerStarts.Add(1)
			return nil
		}},
	})
	if result.code != 1 || result.err == nil {
		t.Fatalf("malformed receipt was accepted: %+v", result)
	}
	if got := providerStarts.Load(); got != 0 {
		t.Fatalf("malformed receipt crossed provider Start %d times", got)
	}
}

func recordRunnerSupervisorReceipt(t *testing.T, fixture *runnerRefreshFixture, numericTaskID int64) {
	t.Helper()
	if err := fixture.td.RecordSupervisorReceipt(*runnerSupervisorReceipt(t, fixture, numericTaskID)); err != nil {
		t.Fatal(err)
	}
}

func runnerSupervisorReceipt(t *testing.T, fixture *runnerRefreshFixture, numericTaskID int64) *supervisorreceipt.SupervisorReceipt {
	t.Helper()
	submit, err := fixture.td.ReadSubmission()
	if err != nil {
		t.Fatal(err)
	}
	id := numericTaskID
	receipt, err := (queueobservation.Observation{
		Matched: true,
		State:   queueprotocol.StateQueued,
		Identity: queueprotocol.Identity{
			RootID:        submit.RootID,
			TaskID:        submit.TaskID,
			SpecSHA256:    submit.SpecSHA256,
			MetaSHA256:    submit.MetaSHA256,
			NumericTaskID: &id,
		},
		Binding:       submit.Supervisor,
		NumericTaskID: numericTaskID,
	}).Receipt()
	if err != nil {
		t.Fatal(err)
	}
	return receipt
}

type runnerObservationTestCall struct {
	entered      chan struct{}
	observerDone chan struct{}
	done         chan struct{}
	release      func()
	released     <-chan struct{}
	client       *pueue.Client
	observation  queueobservation.Observation
	response     controlresponse.Envelope
	err          error
}

func startRunnerObservationTestCall(t *testing.T, ctx context.Context, fixture *runnerRefreshFixture) *runnerObservationTestCall {
	t.Helper()
	_, meta, preparedErr := fixture.td.PreparedRecords()
	if preparedErr != nil {
		t.Fatal(preparedErr)
	}
	call := newRunnerObservationTestCall()
	options := pueue.Options{
		Environment: fixture.environment, ObservationTimeout: queuewindow.ObservationTimeout,
		Observer: call.observe,
	}
	go func() {
		call.client, call.observation, call.err = runnerobservation.Reconcile(ctx, fixture.store.Root, &call.response, fixture.td, fixture.req, meta, observationSupervisorOptions(options, installation.ExecutableLookup{}, nil))
		close(call.done)
	}()
	registerRunnerObservationTestCleanup(t, ctx, call)
	return call
}

func newRunnerObservationTestCall() *runnerObservationTestCall {
	released := make(chan struct{})
	return &runnerObservationTestCall{
		entered: make(chan struct{}), observerDone: make(chan struct{}), done: make(chan struct{}),
		release: sync.OnceFunc(func() { close(released) }), released: released, response: controlresponse.New("run"),
	}
}

func (call *runnerObservationTestCall) observe(event queueprotocol.CommandEvent) {
	if event.Stage != "completed" || !slices.Contains(event.Argv, "status") {
		return
	}
	close(call.entered)
	<-call.released
	close(call.observerDone)
}

func registerRunnerObservationTestCleanup(t *testing.T, ctx context.Context, call *runnerObservationTestCall) {
	t.Helper()
	t.Cleanup(func() {
		call.release()
		cleanupContext, cancel := context.WithTimeout(context.WithoutCancel(ctx), hanglimit.Duration)
		defer cancel()
		queuewindow.Wait(t, cleanupContext, call.done, "runner caller cleanup")
		queuewindow.Wait(t, cleanupContext, call.observerDone, "runner observer cleanup")
		if call.observation.Pending != nil {
			queuewindow.Wait(t, cleanupContext, call.observation.Pending.Done(), "runner pending cleanup")
		}
		if call.client != nil {
			if closeErr := call.client.CloseAfterPending(call.err); closeErr != nil {
				t.Error(closeErr)
			}
		}
	})
}

func prepareRunnerObservationDeadlineTask(t *testing.T, fixture *runnerRefreshFixture) {
	t.Helper()
	_, meta, preparedErr := fixture.td.PreparedRecords()
	if preparedErr != nil {
		t.Fatal(preparedErr)
	}
	brief, briefErr := fixture.td.ReadBrief()
	if briefErr != nil {
		t.Fatal(briefErr)
	}
	// Create a separate immutable task, keeping the original fixture records
	// intact and reusing its bound supervisor and valid provider profile.
	request := *fixture.req
	request.TaskID = strings.Repeat("9", 32)
	request.BudgetNanos = int64(time.Second)
	request.RequestedConfig.Budget = time.Second.String()
	meta.TaskID, meta.RequestedConfig = request.TaskID, request.RequestedConfig
	if closeErr := fixture.td.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	td, createErr := fixture.store.CreateTask(request.TaskID, &request, brief, meta)
	if createErr != nil {
		t.Fatal(createErr)
	}
	fixture.td, fixture.req = td, &request
	permit, permitErr := td.PrepareSubmission(fixture.supervisor.Binding())
	if permitErr != nil {
		t.Fatal(permitErr)
	}
	if releaseErr := permit.Release(); releaseErr != nil {
		t.Fatal(releaseErr)
	}
	runnerqueue.Running(t, filepath.Join(fixture.base, "status.json"), fixture.store.RootID, request.TaskID, 7)
}

func assertRunnerObservationTestExpiredResponse(t *testing.T, fixture *runnerRefreshFixture, code int, stdout, stderr []byte) {
	t.Helper()
	if code != 1 || len(stderr) != 0 {
		t.Fatalf("expired public runner exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	var response controlresponse.Envelope
	if decodeErr := json.Unmarshal(stdout, &response); decodeErr != nil {
		t.Fatal(decodeErr)
	}
	if response.RootID != fixture.store.RootID || response.TaskID != fixture.req.TaskID {
		t.Fatalf("public runner lost the saved task identity: %+v", response)
	}
	if response.Admission != task.AdmissionUnknown.String() || response.Pending == nil || response.Outcome != nil || !strings.Contains(response.Error, queueprotocol.ErrInFlight.Error()) {
		t.Fatalf("expired public runner invented admission or lost uncertainty: %+v", response)
	}
}

func assertRunnerObservationTestNoProviderStart(t *testing.T, fixture *runnerRefreshFixture, starts int32) {
	t.Helper()
	if starts != 0 {
		t.Errorf("expired runner reached the provider Start hook %d times", starts)
	}
	assertRunnerObservationTestNoReceipt(t, fixture)
	for _, name := range []string{"provider.start", "provider.started.json", "provider.exit", "outcome.json"} {
		if _, statErr := os.Stat(filepath.Join(fixture.td.Dir, name)); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("expired runner created %s: %v", name, statErr)
		}
	}
}

func assertRunnerObservationTestNoReceipt(t *testing.T, fixture *runnerRefreshFixture) {
	t.Helper()
	if receipt, receiptErr := fixture.td.ReadSupervisorReceipt(); !errors.Is(receiptErr, os.ErrNotExist) {
		t.Fatalf("unfinished runner observation published a receipt: receipt=%+v err=%v", receipt, receiptErr)
	}
}

func assertRunnerObservationTestReceipt(t *testing.T, fixture *runnerRefreshFixture, numericTaskID int64) {
	t.Helper()
	receipt, err := fixture.td.ReadSupervisorReceipt()
	if err != nil || receipt.NumericTaskID != numericTaskID {
		t.Fatalf("durable runner receipt = %+v err=%v, want task %d", receipt, err, numericTaskID)
	}
}

func assertRunnerObservationTestAdmitted(t *testing.T, fixture *runnerRefreshFixture, call *runnerObservationTestCall) {
	t.Helper()
	if !call.observation.Matched || call.observation.State != queueprotocol.StateRunning || call.observation.NumericTaskID != 7 || call.observation.Pending != nil {
		t.Fatalf("runner did not match the completed running row: %+v", call.observation)
	}
	if call.response.Admission != task.AdmissionAdmitted.String() || call.response.Pending != nil || call.response.Outcome != nil {
		t.Fatalf("runner response did not retain only observed admission: %+v", call.response)
	}
	submission, submitErr := fixture.td.ReadSubmission()
	if submitErr != nil {
		t.Fatal(submitErr)
	}
	receipt, receiptErr := fixture.td.ReadSupervisorReceipt()
	if receiptErr != nil {
		t.Fatal(receiptErr)
	}
	if receipt.NumericTaskID != 7 || receipt.Label != submission.Label || receipt.SpecSHA256 != submission.SpecSHA256 || receipt.MetaSHA256 != submission.MetaSHA256 {
		t.Fatalf("runner receipt did not preserve its exact saved submission: receipt=%+v submission=%+v", receipt, submission)
	}
}

const lifetimeWorkerDiagnosticMarker = "delegate: lifetime worker failed: causes="

// A lifetime worker that fails before its provider starts leaves only the
// supervisor log as evidence. The worker adds one line naming its causes by
// code-owned identity, so the log attributes the failure without error text.
func TestLifetimeWorkerFailureRecordsPrivateCause(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const lifetimeGuardianSecretSentinel = "guardian-secret-sentinel-5f0c"
	missingRoot := filepath.Join(base, lifetimeGuardianSecretSentinel)
	var stdout, stderr bytes.Buffer
	parsed := runnerargs.Values{Root: missingRoot, TaskID: strings.Repeat("e", 32), Supervised: true, LifetimeChild: true}
	if code := runRunnerOutput(parsed, &stdout, &stderr, Dependencies{}.normalized()); code == 0 {
		t.Fatalf("worker on a missing root succeeded; stderr = %q", stderr.String())
	}
	var diagnostics []string
	for line := range strings.Lines(stderr.String()) {
		if _, causes, found := strings.Cut(line, lifetimeWorkerDiagnosticMarker); found {
			diagnostics = append(diagnostics, causes)
		}
	}
	if len(diagnostics) != 1 || diagnostics[0] == "\n" {
		t.Fatalf("worker diagnostics = %q, want one line naming causes; stderr = %q", diagnostics, stderr.String())
	}
	if strings.Contains(diagnostics[0], lifetimeGuardianSecretSentinel) || strings.Contains(diagnostics[0], base) {
		t.Fatalf("worker diagnostic disclosed error text: %q", diagnostics[0])
	}
}

// Only the guardian-supervised lifetime worker writes the diagnostic; other
// runner modes keep their existing output.
func TestNonLifetimeRunnerFailureHasNoWorkerDiagnostic(t *testing.T) {
	var stdout, stderr bytes.Buffer
	parsed := runnerargs.Values{Root: filepath.Join(t.TempDir(), "missing"), TaskID: strings.Repeat("e", 32)}
	if code := runRunnerOutput(parsed, &stdout, &stderr, Dependencies{}.normalized()); code == 0 {
		t.Fatal("runner on a missing root succeeded")
	}
	if strings.Contains(stderr.String(), lifetimeWorkerDiagnosticMarker) {
		t.Fatalf("non-lifetime runner wrote the worker diagnostic: %q", stderr.String())
	}
}
