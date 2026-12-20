package gatewayservice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/upgradefixture"

	sourceconflict "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/sourceconflict"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/guijournal"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/invocation"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/slotfixture"

	guiobservation "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/observation"

	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/servicefault"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

type refusingGUIObservationRunner struct{ calls int }

func TestGUIUpgradeRetryProvesActiveRenameBeforeRetiringPriorSeed(t *testing.T) {
	f, runner, request := newGUIUpgradeTest(t)
	operation := "upgrade-v1:" + strings.Repeat("b", 32)
	runner.child = func(_ context.Context, r guiupgrade.Request) (guiupgrade.Result, error) {
		return upgradefixture.Reply(r, 3, operation, "migrating", true), nil
	}
	first, err := f.manager.RunGUIUpgrade(f.ctx, request)
	if err != nil || !first.Pending || first.OperationID != operation {
		t.Fatalf("initial pending result = %+v, %v", first, err)
	}
	runner.wg.Wait()
	view := invocation.Inspect(request.Profile)
	previous := view.Record(first.Invocation)
	saved := guiObservationSnapshot(t, previous)
	fault := errors.New("unproven active rename")
	original := f.manager.slot
	f.manager.slot = invocation.New(request.Profile, slotfixture.RefuseReplacement(view, first.Invocation, fault))
	// First fail after the production rename. Then retry while the replacement
	// is visible, but the same directory still cannot be made durable.
	for attempt := range 2 {
		result, retryErr := f.manager.RunGUIUpgrade(f.ctx, request)
		if !errors.Is(retryErr, fault) || result.Invocation != "" || runner.registry.Starts() != 1 {
			t.Fatalf("attempt %d: result=%+v err=%v starts=%d", attempt, result, retryErr, runner.registry.Starts())
		}
		assertRetainedSeed(t, previous, saved, attempt)
	}
	observed, err := f.manager.ObserveGUIUpgradeProgress(f.ctx, guiInvocationComparison(request))
	if err != nil || observed.Progress == nil || observed.Progress.ExpectedOperation != operation || observed.Progress.Attempted {
		t.Fatalf("passive observation of staged invocation: %+v, %v", observed, err)
	}
	f.manager.slot = original
	result, err := f.manager.RunGUIUpgrade(f.ctx, request)
	if err != nil || result.OperationID != operation || runner.registry.Starts() != 2 {
		t.Fatalf("recovery changed intent or repeated launch: result=%+v err=%v starts=%d", result, err, runner.registry.Starts())
	}
}

func assertRetainedSeed(t *testing.T, previous string, saved map[string]string, attempt int) {
	t.Helper()
	if _, err := os.Stat(previous); err != nil {
		t.Fatalf("attempt %d retired the prior seed before proving its replacement: %v", attempt, err)
	}
	if !reflect.DeepEqual(saved, guiObservationSnapshot(t, previous)) {
		t.Fatal("prior seed changed during failed publication")
	}
}

func TestGUIUpgradeObservationNeedsDurableResultBeforeSuccess(t *testing.T) {
	f, runner, request := newGUIUpgradeTest(t)
	result, err := f.manager.RunGUIUpgrade(f.ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	runner.wg.Wait()
	original := f.manager.slot
	active, found, err := original.Active()
	if err != nil || !found {
		t.Fatalf("active = %v, %v", found, err)
	}
	fault := errors.New("unproven result")
	f.manager.slot = invocation.New(request.Profile, func(path string) error {
		if path == original.Record(active.Invocation) {
			return fault
		}
		return guijournal.Barrier(path)
	})
	observed, err := f.manager.ObserveGUIUpgradeProgress(f.ctx, guiInvocationComparison(request))
	if err != nil || observed.Progress == nil || !observed.Progress.ResultPresent {
		t.Fatalf("passive observation of result: %+v, %v", observed, err)
	}
	refused, err := f.manager.observeGUIUpgrade(f.ctx, active)
	if !errors.Is(err, fault) || len(refused.Response) != 0 {
		t.Fatalf("observed unproven child success = %d bytes, %v", len(refused.Response), err)
	}
	f.manager.slot = original
	retry, err := f.manager.observeGUIUpgrade(f.ctx, active)
	if err != nil || !reflect.DeepEqual(result, retry) || runner.registry.Starts() != 1 {
		t.Fatalf("result after recovery = %+v, %v, starts=%d", retry, err, runner.registry.Starts())
	}
}

func (r *refusingGUIObservationRunner) Run(context.Context, string, []string) (Result, error) {
	r.calls++
	return Result{}, servicefault.ErrManager
}

func (r *refusingGUIObservationRunner) Probe(context.Context, string, []string) (int, error) {
	r.calls++
	return -1, servicefault.ErrManager
}

func guiObservationSnapshot(t *testing.T, directory string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			files[path] = "directory"
			return nil
		}
		data, err := os.ReadFile(path)
		if err == nil {
			files[path] = string(data)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestGUIUpgradeInvocationObservationReadsOnlyImmutableFacts(t *testing.T) {
	f, _, requested := newGUIUpgradeTest(t)
	runner := &refusingGUIObservationRunner{}
	f.manager.config.Runner = runner
	var previous guiupgrade.Request
	if err := f.manager.WithProfileLock(f.ctx, func() error {
		var err error
		previous, _, err = f.manager.prepareGUIUpgrade(f.ctx, requested)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// Passive comparison does not borrow child acceptance/PATH authority and
	// does not read mutable child progress, even when that progress is invalid.

	if err := os.WriteFile(f.manager.slot.File(previous, "result.json"), []byte("not a result"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := guiObservationSnapshot(t, requested.Profile)
	for _, kind := range []string{"equal", "target", "source", "scope", "source_and_target"} {
		t.Run(kind, func(t *testing.T) {
			current := guiChangedComparison(requested, kind)
			start := time.Now()
			observed, err := f.manager.ObserveGUIUpgradeInvocation(f.ctx, guiInvocationComparison(current))
			want := &guiobservation.GUIUpgradeRetainedFacts{SelectedExecutable: previous.Executable, ScopeMatches: kind != "scope", SavedSourceMatches: kind == "equal" || kind == "target", SelectedExecutableMatches: kind != "target" && kind != "source_and_target"}
			if err != nil || observed.State != "observed" || !reflect.DeepEqual(observed.Retained, want) || observed.ObservedAt.Before(start) {
				t.Fatalf("retained facts: %+v want=%+v err=%v", observed, want, err)
			}
			if !reflect.DeepEqual(before, guiObservationSnapshot(t, requested.Profile)) || runner.calls != 0 {
				t.Fatal("retained observation changed journal or called launchd")
			}
		})
	}
}

func TestGUIUpgradeRetainedTargetConflictNamesActualComparison(t *testing.T) {
	f, _, requested := newGUIUpgradeTest(t)
	var previous guiupgrade.Request
	if err := f.manager.WithProfileLock(f.ctx, func() error {
		var err error
		previous, _, err = f.manager.prepareGUIUpgrade(f.ctx, requested)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	requested.Executable += "-different"
	_, _, err := f.manager.reconcileGUIUpgrade(f.ctx, requested, previous)
	detail := sourceconflict.ConflictDetail(err)
	if !errors.Is(err, task.ErrRequestConflict) || detail == nil || detail.Stage != "retained_target" || detail.Cause != "selected_executable_changed" {
		t.Fatalf("retained target conflict lacks exact comparison: detail=%+v err=%v", detail, err)
	}
	if got := sourceconflict.ConflictDetail(errors.Join(err, guiupgrade.ErrRecord)); got != nil {
		t.Fatalf("mixed fault became pure comparison: %+v", got)
	}
}

func TestGUIUpgradeInvocationObservationDistinguishesUnavailableFacts(t *testing.T) {
	f, _, requested := newGUIUpgradeTest(t)
	runner := &refusingGUIObservationRunner{}
	f.manager.config.Runner = runner
	before := guiObservationSnapshot(t, requested.Profile)
	canceled, cancel := context.WithCancel(f.ctx)
	cancel()
	observed, err := f.manager.ObserveGUIUpgradeInvocation(canceled, guiInvocationComparison(requested))
	if !errors.Is(err, context.Canceled) || observed.State != "unobserved" || observed.Retained != nil {
		t.Fatalf("cancellation fabricated absence: %+v %v", observed, err)
	}
	invalid := requested
	invalid.SavedSource.Context = "other"
	observed, err = f.manager.ObserveGUIUpgradeInvocation(f.ctx, guiInvocationComparison(invalid))
	if !errors.Is(err, servicedef.ErrConfiguration) || observed.State != "unobserved" || observed.Retained != nil {
		t.Fatalf("invalid input fabricated facts: %+v %v", observed, err)
	}
	f.manager.config.Platform = servicedef.Linux
	observed, err = f.manager.ObserveGUIUpgradeInvocation(f.ctx, guiInvocationComparison(requested))
	if err != nil || observed.State != "not_applicable" || observed.Retained != nil {
		t.Fatalf("unsupported platform fabricated absence: %+v %v", observed, err)
	}
	if !reflect.DeepEqual(before, guiObservationSnapshot(t, requested.Profile)) || runner.calls != 0 {
		t.Fatal("unavailable observation had effects")
	}
}

func TestGUIUpgradeRetainedCompletedResultRejectsUnvalidatedConflictDetail(t *testing.T) {
	f, _, requested := newGUIUpgradeTest(t)
	var previous guiupgrade.Request
	if err := f.manager.WithProfileLock(f.ctx, func() error {
		var err error
		previous, _, err = f.manager.prepareGUIUpgrade(f.ctx, requested)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	result := upgradefixture.Reply(previous, 0, "", "", false)
	var document map[string]json.RawMessage
	if err := json.Unmarshal(result.Response, &document); err != nil {
		t.Fatal(err)
	}
	document["source_conflict"] = json.RawMessage(`{"stage":"/private/example","cause":"arbitrary"}`)
	var err error
	result.Response, err = json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	if writeErr := guijournal.WriteJSON(f.manager.slot.File(previous, "result.json"), result); writeErr != nil {
		t.Fatal(writeErr)
	}
	if markerErr := f.manager.slot.WriteMarker(previous, "cleaned"); markerErr != nil {
		t.Fatal(markerErr)
	}
	_, _, err = f.manager.reconcileGUIUpgrade(f.ctx, requested, previous)
	if !errors.Is(err, guiupgrade.ErrRecord) {
		t.Fatalf("completed retained result accepted unvalidated source_conflict: %v", err)
	}
}

func TestGUIUpgradeRetainedResultAllowsValidatedAndLegacyConflictReplies(t *testing.T) {
	f, _, requested := newGUIUpgradeTest(t)
	var previous guiupgrade.Request
	if err := f.manager.WithProfileLock(f.ctx, func() error {
		var err error
		previous, _, err = f.manager.prepareGUIUpgrade(f.ctx, requested)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, withDetail := range []bool{false, true} {
		result := upgradefixture.Reply(previous, 1, "", "", false)
		var value guiupgrade.PublicResult
		if err := json.Unmarshal(result.Response, &value); err != nil {
			t.Fatal(err)
		}
		value.Failure, value.NextAction = "gateway_source_conflict", "inspect_same_profile"
		if withDetail {
			value.SourceConflict = &sourceconflict.SourceConflictDetail{Stage: sourceconflict.ConflictChildSource, Cause: sourceconflict.ConflictSavedSourceChanged}
		}
		var err error
		result.Response, err = json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := result.Validate(previous); err != nil {
			t.Fatalf("supported result rejected: detail=%t %v", withDetail, err)
		}
	}
}

func TestGUIUpgradeConflictDetailsCoverRetainedComparisons(t *testing.T) {
	f, _, requested := newGUIUpgradeTest(t)
	previous := requested
	previous.Executable += "-retained"
	for _, kind := range []string{"scope", "no_start_target", "maintenance_source", "maintenance_target", "retry_target", "retry_source", "retained_source", "pending_source", "completed_source"} {
		t.Run(kind, func(t *testing.T) {
			current := previous
			stage, cause, err := retainedComparisonConflict(f, &current, previous, kind)
			detail := sourceconflict.ConflictDetail(err)
			if !errors.Is(err, task.ErrRequestConflict) || detail == nil || detail.Stage != stage || detail.Cause != cause {
				t.Fatalf("wrong exact conflict: detail=%+v expected=%s/%s err=%v", detail, stage, cause, err)
			}
		})
	}
}

func retainedComparisonConflict(f *serviceFixture, current *guiupgrade.Request, previous guiupgrade.Request, kind string) (sourceconflict.ConflictStage, sourceconflict.ConflictCause, error) {
	source := sourceconflict.ConflictSavedSourceChanged
	target := sourceconflict.ConflictSelectedExecutableChanged
	switch kind {
	case "scope":
		current.ExpectedRoot += "-other"
		_, _, err := f.manager.reconcileGUIUpgrade(f.ctx, *current, previous)
		return sourceconflict.ConflictRetainedScope, sourceconflict.ConflictScopeChanged, err
	case "no_start_target":
		previous.NoNewNativeOperation = true
		current.Executable += "-other"
		return sourceconflict.ConflictNoStartIntent, target, current.RetainNoStartIntent(previous)
	case "maintenance_source", "maintenance_target":
		return maintenanceComparisonConflict(current, previous, kind)
	case "retry_target":
		current.Executable += "-other"
		return sourceconflict.ConflictRetryIntent, target, current.RetainRetryIntent(previous, guiupgrade.Result{ExitCode: 1, Response: []byte(`{}`)})
	case "retry_source":
		current.SavedSource.Executable += "-other"
		result, err := upgradefixture.VerificationFailure(previous, "verify_initial_installation", false)
		if err != nil {
			return sourceconflict.ConflictRetryIntent, source, err
		}
		return sourceconflict.ConflictRetryIntent, source, current.RetainRetryIntent(previous, result)
	case "retained_source":
		current.SavedSource.Executable += "-other"
		return sourceconflict.ConflictRetainedSource, source, current.RetainIntent(previous, guiupgrade.Result{})
	case "pending_source":
		current.SavedSource.Executable = previous.Executable
		return sourceconflict.ConflictPendingSource, source, current.RetainIntent(previous, guiupgrade.Result{Pending: true, OperationID: "existing-operation"})
	case "completed_source":
		_, _, err := f.manager.reconcileCompletedGUIUpgrade(f.ctx, *current, previous)
		return sourceconflict.ConflictCompletedSource, source, err
	default:
		return "", "", servicedef.ErrConfiguration
	}
}

func maintenanceComparisonConflict(current *guiupgrade.Request, previous guiupgrade.Request, kind string) (sourceconflict.ConflictStage, sourceconflict.ConflictCause, error) {
	cause := sourceconflict.ConflictSelectedExecutableChanged
	if kind == "maintenance_source" {
		current.SavedSource.Executable += "-other"
		cause = sourceconflict.ConflictSavedSourceChanged
	} else {
		current.Executable += "-other"
	}
	result, err := upgradefixture.MaintenancePending(previous)
	if err != nil {
		return sourceconflict.ConflictMaintenancePendingIntent, cause, err
	}
	return sourceconflict.ConflictMaintenancePendingIntent, cause, current.RetainRetryIntent(previous, result)
}

func guiInvocationComparison(request guiupgrade.Request) guiobservation.GUIUpgradeInvocationComparison {
	return guiobservation.GUIUpgradeInvocationComparison{Profile: request.Profile, Root: request.Root, ExpectedRoot: request.ExpectedRoot, SavedSource: request.SavedSource, Executable: request.Executable}
}

func TestGUIUpgradeInvocationObservationAbsentAndCorruptFacts(t *testing.T) {
	f, _, request := newGUIUpgradeTest(t)
	runner := &refusingGUIObservationRunner{}
	f.manager.config.Runner = runner
	before := guiObservationSnapshot(t, request.Profile)
	observed, err := f.manager.ObserveGUIUpgradeInvocation(f.ctx, guiInvocationComparison(request))
	if err != nil || observed.State != "absent" || observed.Retained != nil || observed.ObservedAt.IsZero() {
		t.Fatalf("absent facts: %+v %v", observed, err)
	}
	if !reflect.DeepEqual(before, guiObservationSnapshot(t, request.Profile)) || runner.calls != 0 {
		t.Fatal("absent observation had effects")
	}
	var previous guiupgrade.Request
	if prepareErr := f.manager.WithProfileLock(f.ctx, func() error {
		var prepareErr error
		previous, _, prepareErr = f.manager.prepareGUIUpgrade(f.ctx, request)
		return prepareErr
	}); prepareErr != nil {
		t.Fatal(prepareErr)
	}
	if writeErr := os.WriteFile(f.manager.slot.File(previous, "request.json"), []byte("{}"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	before = guiObservationSnapshot(t, request.Profile)
	observed, err = f.manager.ObserveGUIUpgradeInvocation(f.ctx, guiInvocationComparison(request))
	if err == nil || observed.State != "unobserved" || observed.Retained != nil {
		t.Fatalf("corrupt record fabricated facts: %+v %v", observed, err)
	}
	if !reflect.DeepEqual(before, guiObservationSnapshot(t, request.Profile)) || runner.calls != 0 {
		t.Fatal("corrupt observation had effects")
	}
}

func guiChangedComparison(requested guiupgrade.Request, kind string) guiupgrade.Request {
	current := requested
	switch kind {
	case "target":
		current.Executable += "-different"
	case "source":
		current.SavedSource.Executable += "-different"
	case "scope":
		current.ExpectedRoot += "-different"
		current.SavedSource.Context = current.ExpectedRoot
	case "source_and_target":
		current.Executable += "-different"
		current.SavedSource.Executable += "-different"
	}
	return current
}

func TestGUIUpgradeProgressObservationReadsValidatedJournalWithoutEffects(t *testing.T) {
	for _, kind := range []string{"empty", "result", "result_without_upgrade", "proof", "unknown_phase", "parent_phase", "corrupt_result", "contradictory", "corrupt_marker"} {
		t.Run(kind, func(t *testing.T) {
			f, _, request := newGUIUpgradeTest(t)
			if kind == "proof" {
				request.NoNewNativeOperation = true
			} else {
				request.ExpectedOperation = "upgrade-v1:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
			}
			var previous guiupgrade.Request
			if err := f.manager.WithProfileLock(f.ctx, func() error {
				var err error
				previous, _, err = f.manager.prepareGUIUpgrade(f.ctx, request)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			configureGUIProgressJournal(t, f.manager, previous, kind)
			runner := &refusingGUIObservationRunner{}
			f.manager.config.Runner = runner
			before := guiObservationSnapshot(t, request.Profile)
			observation, err := f.manager.ObserveGUIUpgradeProgress(f.ctx, guiInvocationComparison(request))
			assertGUIProgressJournalObservation(t, observation, err, previous, kind)
			immutable, immutableErr := f.manager.ObserveGUIUpgradeInvocation(f.ctx, guiInvocationComparison(request))
			if immutableErr != nil || immutable.State != "observed" || immutable.Progress != nil {
				t.Fatalf("immutable mode read mutable progress: %+v %v", immutable, immutableErr)
			}
			if !reflect.DeepEqual(before, guiObservationSnapshot(t, request.Profile)) || runner.calls != 0 {
				t.Fatal("progress observation changed journal or called launchd")
			}
		})
	}
}

func configureGUIProgressJournal(t *testing.T, manager *Manager, request guiupgrade.Request, kind string) {
	t.Helper()
	if kind == "empty" {
		return
	}
	if kind == "corrupt_result" {
		if err := os.WriteFile(manager.slot.File(request, "result.json"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	if kind == "corrupt_marker" {
		if err := os.WriteFile(manager.slot.File(request, "claim"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	if kind == "proof" || kind == "contradictory" {
		if err := guijournal.WriteJSON(manager.slot.File(request, "not_started"), guiupgrade.NotStartedProof{Invocation: request.Invocation, ExitCode: 17}); err != nil {
			t.Fatal(err)
		}
	}
	if kind == "proof" {
		if err := manager.slot.WriteMarker(request, "cleaned"); err != nil {
			t.Fatal(err)
		}
		return
	}
	writeGUIProgressResult(t, manager, request, kind)
}

func assertGUIProgressJournalObservation(t *testing.T, observed guiobservation.GUIUpgradeInvocationObservation, err error, previous guiupgrade.Request, kind string) {
	t.Helper()
	if kind == "corrupt_result" || kind == "contradictory" || kind == "corrupt_marker" {
		if err == nil || observed.State != "unobserved" || observed.Retained != nil || observed.Progress != nil {
			t.Fatalf("invalid progress fabricated facts: %+v %v", observed, err)
		}
		return
	}
	if err != nil || observed.State != "observed" || observed.Retained == nil || observed.Progress == nil {
		t.Fatalf("progress missing: %+v %v", observed, err)
	}
	want := expectedGUIProgressFacts(previous, kind)
	if !reflect.DeepEqual(observed.Progress, want) {
		t.Fatalf("wrong journal facts: got=%+v want=%+v", observed.Progress, want)
	}
	assertGUIProgressRedaction(t, observed, previous)
}

func TestGUIUpgradeProgressObservationWithoutActiveRequest(t *testing.T) {
	f, _, request := newGUIUpgradeTest(t)
	runner := &refusingGUIObservationRunner{}
	f.manager.config.Runner = runner
	before := guiObservationSnapshot(t, request.Profile)
	observed, err := f.manager.ObserveGUIUpgradeProgress(f.ctx, guiInvocationComparison(request))
	if err != nil || observed.State != "absent" || observed.Retained != nil || observed.Progress != nil {
		t.Fatalf("absent request fabricated progress: %+v %v", observed, err)
	}
	if !reflect.DeepEqual(before, guiObservationSnapshot(t, request.Profile)) || runner.calls != 0 {
		t.Fatal("absent progress observation had effects")
	}
}

func writeGUIProgressResult(t *testing.T, manager *Manager, request guiupgrade.Request, kind string) {
	t.Helper()
	result := upgradefixture.Reply(request, 1, request.ExpectedOperation, "awaiting_installation", true)
	var value guiupgrade.PublicResult
	if err := json.Unmarshal(result.Response, &value); err != nil {
		t.Fatal(err)
	}
	value.Upgrade.Phase = "verify_current_installation"
	value.Upgrade.Native.RootContextMatches, value.Upgrade.Native.CapabilitiesVerified = true, true
	value.Failure, value.NextAction = "private-failure-canary", "private-next-canary"
	if kind == "unknown_phase" {
		value.Upgrade.Phase = "/private/unknown-phase-canary"
	}
	if kind == "parent_phase" {
		value.Upgrade.Phase = "gui_invocation_observation"
	}
	if kind == "result_without_upgrade" {
		value.Upgrade = nil
		result.OperationID, result.Phase, result.Pending = "", "", false
	}
	var err error
	result.Response, err = json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if writeErr := guijournal.WriteJSON(manager.slot.File(request, "result.json"), result); writeErr != nil {
		t.Fatal(writeErr)
	}
	for _, marker := range []string{"claim", "joined", "cleaned"} {
		if markerErr := manager.slot.WriteMarker(request, marker); markerErr != nil {
			t.Fatal(markerErr)
		}
	}
}

func expectedGUIProgressFacts(previous guiupgrade.Request, kind string) *guiobservation.GUIUpgradeProgressFacts {
	want := &guiobservation.GUIUpgradeProgressFacts{RequestDeadline: previous.Deadline, ExpectedOperation: previous.ExpectedOperation, NoNewNativeOperation: previous.NoNewNativeOperation, Attempted: true}
	switch kind {
	case "proof":
		code := 17
		want.NotStartedPresent, want.Cleaned, want.NotStartedExitCode = true, true, &code
	case "result_without_upgrade":
		want.ResultPresent, want.Claimed, want.Joined, want.Cleaned = true, true, true, true
		want.Result = &guiobservation.GUIUpgradeResultSynopsis{ExitCode: 1}
	case "result", "unknown_phase", "parent_phase":
		want.ResultPresent, want.Claimed, want.Joined, want.Cleaned = true, true, true, true
		want.Result = &guiobservation.GUIUpgradeResultSynopsis{ExitCode: 1, HasUpgradeProgress: true, PhaseSupported: kind == "result", RootContextMatches: true, CapabilitiesVerified: true, OperationID: "upgrade-v1:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Pending: true}
		if kind == "result" {
			want.Result.Phase = "verify_current_installation"
		}
	}
	return want
}

func assertGUIProgressRedaction(t *testing.T, observed guiobservation.GUIUpgradeInvocationObservation, previous guiupgrade.Request) {
	t.Helper()
	data, encodeErr := json.Marshal(observed)
	if encodeErr != nil {
		t.Fatal(encodeErr)
	}
	for _, private := range []string{"private-failure-canary", "private-next-canary", "/private/unknown-phase-canary", "gui_invocation_observation", previous.ExpectedRoot, previous.RuntimePATH} {
		if len(private) > 0 && bytes.Contains(data, []byte(private)) {
			t.Fatalf("progress echoed private field %q", private)
		}
	}
}

func TestGUIUpgradeEffectResultRejectsPassiveObservationMetadata(t *testing.T) {
	for _, kind := range []string{"absent", "null", "injected"} {
		t.Run(kind, func(t *testing.T) {
			f, request, previous := newGUIEffectResultMetadataFixture(t, kind)
			before := guiObservationSnapshot(t, request.Profile)
			selected, launch, err := f.manager.reconcileGUIUpgrade(f.ctx, request, previous)
			if kind == "injected" {
				if !errors.Is(err, guiupgrade.ErrRecord) {
					t.Fatalf("effecting retained result accepted passive observation metadata: %v", err)
				}
			} else if err != nil || launch || selected.Invocation != previous.Invocation {
				t.Fatalf("legacy effect result rejected: launch=%t err=%v", launch, err)
			}
			if !reflect.DeepEqual(before, guiObservationSnapshot(t, request.Profile)) {
				t.Fatal("metadata validation changed retained records")
			}
		})
	}
}

func guiEffectResultObservationMetadata(t *testing.T, result guiupgrade.Result, kind string) guiupgrade.Result {
	t.Helper()
	if kind == "absent" {
		return result
	}
	var response map[string]json.RawMessage
	if err := json.Unmarshal(result.Response, &response); err != nil {
		t.Fatal(err)
	}
	var upgrade map[string]json.RawMessage
	if err := json.Unmarshal(response["upgrade"], &upgrade); err != nil {
		t.Fatal(err)
	}
	upgrade["invocation_observation"] = json.RawMessage("null")
	if kind == "injected" {
		upgrade["invocation_observation"] = json.RawMessage(`{"state":"observed","progress":{"expected_operation":"/private/canary-operation","result":{"phase":"/private/canary-phase","operation_id":"/private/canary-operation"}}}`)
	}
	var err error
	response["upgrade"], err = json.Marshal(upgrade)
	if err != nil {
		t.Fatal(err)
	}
	result.Response, err = json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func newGUIEffectResultMetadataFixture(t *testing.T, kind string) (*serviceFixture, guiupgrade.Request, guiupgrade.Request) {
	t.Helper()
	f, _, request := newGUIUpgradeTest(t)
	var previous guiupgrade.Request
	if err := f.manager.WithProfileLock(f.ctx, func() error {
		var err error
		previous, _, err = f.manager.prepareGUIUpgrade(f.ctx, request)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	result := upgradefixture.Reply(previous, 0, "", "", false)
	result = guiEffectResultObservationMetadata(t, result, kind)
	if err := guijournal.WriteJSON(f.manager.slot.File(previous, "result.json"), result); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.slot.WriteMarker(previous, "cleaned"); err != nil {
		t.Fatal(err)
	}
	return f, request, previous
}
