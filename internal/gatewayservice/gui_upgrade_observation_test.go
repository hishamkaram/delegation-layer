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
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

type refusingGUIObservationRunner struct{ calls int }

func (r *refusingGUIObservationRunner) Run(context.Context, string, []string) (Result, error) {
	r.calls++
	return Result{}, ErrManager
}

func (r *refusingGUIObservationRunner) Probe(context.Context, string, []string) (int, error) {
	r.calls++
	return -1, ErrManager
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
	var previous GUIUpgradeRequest
	if err := f.manager.WithProfileLock(f.ctx, func() error {
		var err error
		previous, _, err = f.manager.prepareGUIUpgrade(f.ctx, requested)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// Passive comparison does not borrow child acceptance/PATH authority and
	// does not read mutable child progress, even when that progress is invalid.

	if err := os.WriteFile(f.manager.guiFile(previous, "result.json"), []byte("not a result"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := guiObservationSnapshot(t, requested.Profile)
	for _, kind := range []string{"equal", "target", "source", "scope", "source_and_target"} {
		t.Run(kind, func(t *testing.T) {
			current := guiChangedComparison(requested, kind)
			start := time.Now()
			observed, err := f.manager.ObserveGUIUpgradeInvocation(f.ctx, guiInvocationComparison(current))
			want := &GUIUpgradeRetainedFacts{SelectedExecutable: previous.Executable, ScopeMatches: kind != "scope", SavedSourceMatches: kind == "equal" || kind == "target", SelectedExecutableMatches: kind != "target" && kind != "source_and_target"}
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
	var previous GUIUpgradeRequest
	if err := f.manager.WithProfileLock(f.ctx, func() error {
		var err error
		previous, _, err = f.manager.prepareGUIUpgrade(f.ctx, requested)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	requested.Executable += "-different"
	_, _, err := f.manager.reconcileGUIUpgrade(f.ctx, requested, previous)
	detail := GUIUpgradeConflictDetail(err)
	if !errors.Is(err, task.ErrRequestConflict) || detail == nil || detail.Stage != "retained_target" || detail.Cause != "selected_executable_changed" {
		t.Fatalf("retained target conflict lacks exact comparison: detail=%+v err=%v", detail, err)
	}
	if got := GUIUpgradeConflictDetail(errors.Join(err, ErrGUIUpgradeRecord)); got != nil {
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
	if !errors.Is(err, ErrConfiguration) || observed.State != "unobserved" || observed.Retained != nil {
		t.Fatalf("invalid input fabricated facts: %+v %v", observed, err)
	}
	f.manager.config.Platform = Linux
	observed, err = f.manager.ObserveGUIUpgradeInvocation(f.ctx, guiInvocationComparison(requested))
	if err != nil || observed.State != "not_applicable" || observed.Retained != nil {
		t.Fatalf("unsupported platform fabricated absence: %+v %v", observed, err)
	}
	if !reflect.DeepEqual(before, guiObservationSnapshot(t, requested.Profile)) || runner.calls != 0 {
		t.Fatal("unavailable observation had effects")
	}
}

func TestGUIUpgradeNoStartConflictUsesEvaluatedSourceFirst(t *testing.T) {
	previous := GUIUpgradeRequest{Executable: "/original", SavedSource: GUIUpgradeSource{Executable: "/saved"}, NoNewNativeOperation: true}
	requested := previous
	requested.Executable, requested.SavedSource.Executable = "/different", "/different-saved"
	err := requested.retainGUINoStartIntent(previous)
	detail := GUIUpgradeConflictDetail(err)
	if detail == nil || detail.Stage != "no_start_intent" || detail.Cause != "saved_source_changed" {
		t.Fatalf("wrong evaluated coordinate: %+v %v", detail, err)
	}
}

func TestGUIUpgradeRetainedCompletedResultRejectsUnvalidatedConflictDetail(t *testing.T) {
	f, _, requested := newGUIUpgradeTest(t)
	var previous GUIUpgradeRequest
	if err := f.manager.WithProfileLock(f.ctx, func() error {
		var err error
		previous, _, err = f.manager.prepareGUIUpgrade(f.ctx, requested)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	result := guiTestReply(previous, 0, "", "", false)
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
	if writeErr := guiWriteJSON(f.manager.guiFile(previous, "result.json"), result); writeErr != nil {
		t.Fatal(writeErr)
	}
	if markerErr := f.manager.writeGUIMarker(previous, "cleaned"); markerErr != nil {
		t.Fatal(markerErr)
	}
	_, _, err = f.manager.reconcileGUIUpgrade(f.ctx, requested, previous)
	if !errors.Is(err, ErrGUIUpgradeRecord) {
		t.Fatalf("completed retained result accepted unvalidated source_conflict: %v", err)
	}
}

func TestGUIUpgradeRetainedResultAllowsValidatedAndLegacyConflictReplies(t *testing.T) {
	f, _, requested := newGUIUpgradeTest(t)
	var previous GUIUpgradeRequest
	if err := f.manager.WithProfileLock(f.ctx, func() error {
		var err error
		previous, _, err = f.manager.prepareGUIUpgrade(f.ctx, requested)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, withDetail := range []bool{false, true} {
		result := guiTestReply(previous, 1, "", "", false)
		var value guiPublicUpgrade
		if err := json.Unmarshal(result.Response, &value); err != nil {
			t.Fatal(err)
		}
		value.Failure, value.NextAction = "gateway_source_conflict", "inspect_same_profile"
		if withDetail {
			value.SourceConflict = &GUIUpgradeSourceConflictDetail{Stage: GUIConflictChildSource, Cause: GUIConflictSavedSourceChanged}
		}
		var err error
		result.Response, err = json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := result.validate(previous); err != nil {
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
			detail := GUIUpgradeConflictDetail(err)
			if !errors.Is(err, task.ErrRequestConflict) || detail == nil || detail.Stage != stage || detail.Cause != cause {
				t.Fatalf("wrong exact conflict: detail=%+v expected=%s/%s err=%v", detail, stage, cause, err)
			}
		})
	}
}

func retainedComparisonConflict(f *serviceFixture, current *GUIUpgradeRequest, previous GUIUpgradeRequest, kind string) (GUIUpgradeConflictStage, GUIUpgradeConflictCause, error) {
	source := GUIConflictSavedSourceChanged
	target := GUIConflictSelectedExecutableChanged
	switch kind {
	case "scope":
		current.ExpectedRoot += "-other"
		_, _, err := f.manager.reconcileGUIUpgrade(f.ctx, *current, previous)
		return GUIConflictRetainedScope, GUIConflictScopeChanged, err
	case "no_start_target":
		previous.NoNewNativeOperation = true
		current.Executable += "-other"
		return GUIConflictNoStartIntent, target, current.retainGUINoStartIntent(previous)
	case "maintenance_source", "maintenance_target":
		return maintenanceComparisonConflict(current, previous, kind)
	case "retry_target":
		current.Executable += "-other"
		return GUIConflictRetryIntent, target, current.retainGUIRetryIntent(previous, GUIUpgradeResult{ExitCode: 1, Response: []byte(`{}`)})
	case "retry_source":
		current.SavedSource.Executable += "-other"
		result, err := guiVerificationFailure(previous, "verify_initial_installation", false)
		if err != nil {
			return GUIConflictRetryIntent, source, err
		}
		return GUIConflictRetryIntent, source, current.retainGUIRetryIntent(previous, result)
	case "retained_source":
		current.SavedSource.Executable += "-other"
		return GUIConflictRetainedSource, source, current.retainGUIIntent(previous, GUIUpgradeResult{})
	case "pending_source":
		current.SavedSource.Executable = previous.Executable
		return GUIConflictPendingSource, source, current.retainGUIIntent(previous, GUIUpgradeResult{Pending: true, OperationID: "existing-operation"})
	case "completed_source":
		_, _, err := f.manager.reconcileCompletedGUIUpgrade(f.ctx, *current, previous)
		return GUIConflictCompletedSource, source, err
	default:
		return "", "", ErrConfiguration
	}
}

func maintenanceComparisonConflict(current *GUIUpgradeRequest, previous GUIUpgradeRequest, kind string) (GUIUpgradeConflictStage, GUIUpgradeConflictCause, error) {
	cause := GUIConflictSelectedExecutableChanged
	if kind == "maintenance_source" {
		current.SavedSource.Executable += "-other"
		cause = GUIConflictSavedSourceChanged
	} else {
		current.Executable += "-other"
	}
	result, err := guiMaintenancePendingReply(previous)
	if err != nil {
		return GUIConflictMaintenancePendingIntent, cause, err
	}
	return GUIConflictMaintenancePendingIntent, cause, current.retainGUIRetryIntent(previous, result)
}

func guiInvocationComparison(request GUIUpgradeRequest) GUIUpgradeInvocationComparison {
	return GUIUpgradeInvocationComparison{Profile: request.Profile, Root: request.Root, ExpectedRoot: request.ExpectedRoot, SavedSource: request.SavedSource, Executable: request.Executable}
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
	var previous GUIUpgradeRequest
	if prepareErr := f.manager.WithProfileLock(f.ctx, func() error {
		var prepareErr error
		previous, _, prepareErr = f.manager.prepareGUIUpgrade(f.ctx, request)
		return prepareErr
	}); prepareErr != nil {
		t.Fatal(prepareErr)
	}
	if writeErr := os.WriteFile(f.manager.guiFile(previous, "request.json"), []byte("{}"), 0o600); writeErr != nil {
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

func guiChangedComparison(requested GUIUpgradeRequest, kind string) GUIUpgradeRequest {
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
			var previous GUIUpgradeRequest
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

func configureGUIProgressJournal(t *testing.T, manager *Manager, request GUIUpgradeRequest, kind string) {
	t.Helper()
	if kind == "empty" {
		return
	}
	if kind == "corrupt_result" {
		if err := os.WriteFile(manager.guiFile(request, "result.json"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	if kind == "corrupt_marker" {
		if err := os.WriteFile(manager.guiFile(request, "claim"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	if kind == "proof" || kind == "contradictory" {
		if err := guiWriteJSON(manager.guiFile(request, "not_started"), guiNotStartedProof{Invocation: request.Invocation, ExitCode: 17}); err != nil {
			t.Fatal(err)
		}
	}
	if kind == "proof" {
		if err := manager.writeGUIMarker(request, "cleaned"); err != nil {
			t.Fatal(err)
		}
		return
	}
	writeGUIProgressResult(t, manager, request, kind)
}

func assertGUIProgressJournalObservation(t *testing.T, observed GUIUpgradeInvocationObservation, err error, previous GUIUpgradeRequest, kind string) {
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

func writeGUIProgressResult(t *testing.T, manager *Manager, request GUIUpgradeRequest, kind string) {
	t.Helper()
	result := guiTestReply(request, 1, request.ExpectedOperation, "awaiting_installation", true)
	var value guiPublicUpgrade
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
	if writeErr := guiWriteJSON(manager.guiFile(request, "result.json"), result); writeErr != nil {
		t.Fatal(writeErr)
	}
	for _, marker := range []string{"claim", "joined", "cleaned"} {
		if markerErr := manager.writeGUIMarker(request, marker); markerErr != nil {
			t.Fatal(markerErr)
		}
	}
}

func expectedGUIProgressFacts(previous GUIUpgradeRequest, kind string) *GUIUpgradeProgressFacts {
	want := &GUIUpgradeProgressFacts{RequestDeadline: previous.Deadline, ExpectedOperation: previous.ExpectedOperation, NoNewNativeOperation: previous.NoNewNativeOperation, Attempted: true}
	switch kind {
	case "proof":
		code := 17
		want.NotStartedPresent, want.Cleaned, want.NotStartedExitCode = true, true, &code
	case "result_without_upgrade":
		want.ResultPresent, want.Claimed, want.Joined, want.Cleaned = true, true, true, true
		want.Result = &GUIUpgradeResultSynopsis{ExitCode: 1}
	case "result", "unknown_phase", "parent_phase":
		want.ResultPresent, want.Claimed, want.Joined, want.Cleaned = true, true, true, true
		want.Result = &GUIUpgradeResultSynopsis{ExitCode: 1, HasUpgradeProgress: true, PhaseSupported: kind == "result", RootContextMatches: true, CapabilitiesVerified: true, OperationID: "upgrade-v1:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Pending: true}
		if kind == "result" {
			want.Result.Phase = "verify_current_installation"
		}
	}
	return want
}

func assertGUIProgressRedaction(t *testing.T, observed GUIUpgradeInvocationObservation, previous GUIUpgradeRequest) {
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
				if !errors.Is(err, ErrGUIUpgradeRecord) {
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

func guiEffectResultObservationMetadata(t *testing.T, result GUIUpgradeResult, kind string) GUIUpgradeResult {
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

func newGUIEffectResultMetadataFixture(t *testing.T, kind string) (*serviceFixture, GUIUpgradeRequest, GUIUpgradeRequest) {
	t.Helper()
	f, _, request := newGUIUpgradeTest(t)
	var previous GUIUpgradeRequest
	if err := f.manager.WithProfileLock(f.ctx, func() error {
		var err error
		previous, _, err = f.manager.prepareGUIUpgrade(f.ctx, request)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	result := guiTestReply(previous, 0, "", "", false)
	result = guiEffectResultObservationMetadata(t, result, kind)
	if err := guiWriteJSON(f.manager.guiFile(previous, "result.json"), result); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.writeGUIMarker(previous, "cleaned"); err != nil {
		t.Fatal(err)
	}
	return f, request, previous
}
