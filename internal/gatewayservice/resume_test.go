package gatewayservice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/upgradefixture"

	guitarget "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/target"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/guijournal"

	guiresume "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/resume"

	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func retainedCurrentFixture(t *testing.T) (*serviceFixture, *guiTestRunner, guiupgrade.Request, guiupgrade.Result) {
	t.Helper()
	f, runner, request := newGUIUpgradeTest(t)
	directory, pathErr := filepath.EvalSymlinks(t.TempDir())
	if pathErr != nil {
		t.Fatal(pathErr)
	}
	request.Executable = filepath.Join(directory, "original-delegate")
	if err := os.WriteFile(request.Executable, []byte("#!/bin/sh\nexit 64\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	request.Version, request.Invocation = 1, strings.Repeat("a", 32)
	request.Deadline = time.Now().Add(-time.Hour).UTC()
	request.RuntimePATH, request.PATHSource = f.manager.config.Path, "invoking_user"
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.slot.Stage(request); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.slot.PublishActive(request); err != nil {
		t.Fatal(err)
	}
	result := upgradefixture.Reply(request, 1, "", "", false)
	var value guiupgrade.PublicResult
	if err := json.Unmarshal(result.Response, &value); err != nil {
		t.Fatal(err)
	}
	value.Upgrade.Phase = "supervisor_transition"
	value.Upgrade.Native.RootContextMatches, value.Upgrade.Native.CapabilitiesVerified = false, false
	var err error
	result.Response, err = json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if writeErr := guijournal.WriteJSON(f.manager.slot.File(request, "result.json"), result); writeErr != nil {
		t.Fatal(writeErr)
	}
	for _, marker := range []string{"attempted", "claim", "joined", "cleaned"} {
		if markerErr := f.manager.slot.WriteMarker(request, marker); markerErr != nil {
			t.Fatal(markerErr)
		}
	}
	return f, runner, request, result
}

func TestRetainedCurrentCrashRetirementAcceptsExactNoNewTransition(t *testing.T) {
	f, _, previous, _ := retainedCurrentFixture(t)
	_, _, flaglessErr := f.manager.reconcileGUIUpgrade(f.ctx, previous, previous)
	if !errors.Is(flaglessErr, guiupgrade.ErrUnknown) {
		t.Fatalf("flagless policy changed: %v", flaglessErr)
	}
	next := previous
	next.Invocation = strings.Repeat("b", 32)
	next.Deadline = time.Now().Add(time.Minute).UTC()
	next.NoNewNativeOperation, next.PATHSource = true, "prior_receipt"
	if err := f.manager.slot.Stage(next); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.slot.PublishActive(next); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.slot.CleanStaging(); err != nil {
		t.Fatalf("retired seed rejected exact readiness-only transition: %v", err)
	}
	if _, err := os.Stat(f.manager.slot.Record(previous.Invocation)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("retired original record was not removed: %v", err)
	}
	active, found, err := f.manager.slot.Active()
	if err != nil || !found || active != next {
		t.Fatalf("retirement changed constrained active seed: %+v %v", active, err)
	}
	result, resumeErr := f.manager.ResumeRetainedGUIUpgradeCurrent(f.ctx, resumeCurrentInput(previous))
	if resumeErr != nil || result.ExitCode != 0 {
		t.Fatalf("same frontend could not resume unattempted NoNew seed: %v", resumeErr)
	}
}

func resumeCurrentInput(request guiupgrade.Request) guiresume.GUIUpgradeResumeCurrentRequest {
	return guiresume.GUIUpgradeResumeCurrentRequest{Profile: request.Profile, Root: request.Root, ExpectedRoot: request.ExpectedRoot, SavedSource: request.SavedSource, Accepted: true}
}

func TestRetainedCurrentAbsentRefusesWithoutCreatingJournal(t *testing.T) {
	f, runner, request := newGUIUpgradeTest(t)
	before := guiObservationSnapshot(t, request.Profile)
	_, err := f.manager.ResumeRetainedGUIUpgradeCurrent(f.ctx, resumeCurrentInput(request))
	reason, pure := guiresume.GUIUpgradeResumeRefusalReason(err)
	if !pure || reason != guiresume.GUIUpgradeResumeAbsent {
		t.Fatalf("absent journal lost actionable refusal: %v", err)
	}
	if !reflect.DeepEqual(before, guiObservationSnapshot(t, request.Profile)) || runner.registry.Starts() != 0 {
		t.Fatal("absent refusal created journal or launched child")
	}
}

func TestRetainedCurrentUnsupportedHostDoesNotInspectJournal(t *testing.T) {
	f, runner, previous, _ := retainedCurrentFixture(t)
	f.manager.config.Platform = servicedef.Linux
	if err := os.WriteFile(filepath.Join(previous.Profile, ".gui-upgrade", "active.json"), []byte("corrupt journal must not be read"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := guiObservationSnapshot(t, previous.Profile)
	_, err := f.manager.ResumeRetainedGUIUpgradeCurrent(f.ctx, resumeCurrentInput(previous))
	if err == nil || err.Error() != "Retained GUI upgrade recovery is supported only on macOS." {
		t.Fatalf("unsupported host misdiagnosed retained state: %v", err)
	}
	if !reflect.DeepEqual(before, guiObservationSnapshot(t, previous.Profile)) || runner.registry.Starts() != 0 {
		t.Fatal("unsupported host read through or changed journal/launch state")
	}
}

func TestRetainedCurrentTargetMetadataRefusalDoesNotPublish(t *testing.T) {
	for _, kind := range []string{"missing", "nonexecutable", "nonregular", "canonical_changed"} {
		t.Run(kind, func(t *testing.T) {
			f, runner, previous, _ := retainedCurrentFixture(t)
			changeRetainedTargetMetadata(t, previous.Executable, kind)
			before := guiObservationSnapshot(t, previous.Profile)
			_, err := f.manager.ResumeRetainedGUIUpgradeCurrent(f.ctx, resumeCurrentInput(previous))
			want := "The selected GUI upgrade executable could not be located or validated."
			if kind == "canonical_changed" {
				want = "The selected GUI upgrade executable no longer resolves to its recorded path."
			}
			if err == nil || err.Error() != want {
				t.Fatalf("target metadata misdiagnosed: kind=%s error=%v", kind, err)
			}
			if !errors.Is(err, guiupgrade.ErrRecord) {
				t.Fatal("target guard lost historical record-error identity")
			}
			if kind == "missing" && !errors.Is(err, os.ErrNotExist) {
				t.Fatal("lookup cause identity lost")
			}
			if !reflect.DeepEqual(before, guiObservationSnapshot(t, previous.Profile)) || runner.registry.Starts() != 0 {
				t.Fatal("target refusal published or launched")
			}
		})
	}
}

func changeRetainedTargetMetadata(t *testing.T, path, kind string) {
	t.Helper()
	if kind == "nonexecutable" {
		if err := os.Chmod(path, 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	switch kind {
	case "nonregular":
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
	case "canonical_changed":
		replacement := filepath.Join(t.TempDir(), "different-target")
		if err := os.WriteFile(replacement, []byte("#!/bin/sh\nexit 64\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(replacement, path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestGUIUpgradeMalformedRequestStillPrecedesTargetLookup(t *testing.T) {
	f, runner, previous, _ := retainedCurrentFixture(t)
	request := previous
	request.Executable = "invalid-relative-target"
	before := guiObservationSnapshot(t, previous.Profile)
	err := f.manager.WithProfileLock(f.ctx, func() error {
		_, _, failure := f.manager.publishGUIUpgrade(f.ctx, request, previous.Invocation)
		return failure
	})
	if !errors.Is(err, guiupgrade.ErrRecord) {
		t.Fatalf("malformed request lost record error: %v", err)
	}
	if _, pure := guitarget.TargetFailureKind(err); pure {
		t.Fatal("malformed request relabeled as target metadata failure")
	}
	if !reflect.DeepEqual(before, guiObservationSnapshot(t, previous.Profile)) || runner.registry.Starts() != 0 {
		t.Fatal("malformed request changed journal or launched")
	}
}

func TestRetainedCurrentPublishesOriginalTargetAndA7ShapedNoNewRequest(t *testing.T) {
	f, _, previous, _ := retainedCurrentFixture(t)
	result, err := f.manager.ResumeRetainedGUIUpgradeCurrent(f.ctx, resumeCurrentInput(previous))
	if err != nil || result.ExitCode != 0 {
		t.Fatalf("qualified resume failed: %+v %v", result, err)
	}
	active, found, err := f.manager.slot.Active()
	if err != nil || !found {
		t.Fatalf("published successor missing: %v", err)
	}
	assertRetainedCurrentPublished(t, previous, active)
	deadline, ok := f.ctx.Deadline()
	if !ok || !active.Deadline.Equal(deadline) {
		t.Fatal("resume reused expired request deadline")
	}
	assertA7GUIRequestShape(t, f.manager, active)
	if _, statErr := os.Stat(f.manager.slot.Record(previous.Invocation)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("prior seed not retired by publication: %v", statErr)
	}
}

func assertRetainedCurrentPublished(t *testing.T, previous, active guiupgrade.Request) {
	t.Helper()
	if active.Invocation == previous.Invocation || active.Executable != previous.Executable || active.SavedSource != previous.SavedSource || active.Root != previous.Root || active.Profile != previous.Profile || active.ExpectedRoot != previous.ExpectedRoot {
		t.Fatal("resume changed immutable identity/source/target coordinates")
	}
	if !active.NoNewNativeOperation || active.ExpectedOperation != "" || active.RuntimePATH != previous.RuntimePATH || active.PATHSource != "prior_receipt" {
		t.Fatalf("resume broadened constraints or PATH: %+v", active)
	}
}

func assertA7GUIRequestShape(t *testing.T, manager *Manager, active guiupgrade.Request) {
	t.Helper()
	// This explicit v1 shape is independent of future guiupgrade.Request fields.
	var legacy struct {
		Version              int               `json:"version"`
		Invocation           string            `json:"invocation"`
		Profile              string            `json:"profile"`
		Executable           string            `json:"executable"`
		Root                 string            `json:"root"`
		ExpectedRoot         string            `json:"expected_root"`
		SavedSource          guiupgrade.Source `json:"saved_source"`
		ExpectedOperation    string            `json:"expected_operation,omitempty"`
		NoNewNativeOperation bool              `json:"no_new_native_operation,omitempty"`
		RuntimePATH          string            `json:"runtime_path"`
		PATHSource           string            `json:"path_source"`
		Accepted             bool              `json:"accepted"`
		Deadline             time.Time         `json:"deadline"`
	}
	data, err := os.ReadFile(manager.slot.File(active, "request.json"))
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&legacy); err != nil {
		t.Fatalf("new wire field broke A7-shaped decoder: %v", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		t.Fatalf("request has trailing JSON: %v", err)
	}
	if !legacy.NoNewNativeOperation || legacy.ExpectedOperation != "" || legacy.Executable != active.Executable {
		t.Fatal("legacy child did not receive restrictive intent")
	}
}

func TestRetainedCurrentRefusesUnqualifiedEvidenceWithoutPublication(t *testing.T) {
	for _, kind := range []string{"no_result", "missing_attempted", "missing_claim", "missing_joined", "missing_cleaned", "preview_phase", "wrong_exit", "handoff", "verified_root", "verified_capabilities", "operation", "contradictory_proof", "corrupt_result", "source_changed", "scope_changed"} {
		t.Run(kind, func(t *testing.T) {
			f, runner, previous, result := retainedCurrentFixture(t)
			input := resumeCurrentInput(previous)
			configureRetainedCurrentRefusal(t, f.manager, previous, &result, &input, kind)
			before := guiObservationSnapshot(t, previous.Profile)
			_, err := f.manager.ResumeRetainedGUIUpgradeCurrent(f.ctx, input)
			if err == nil {
				t.Fatal("unqualified resume was accepted")
			}
			assertRetainedCurrentRefusal(t, kind, err)
			if !reflect.DeepEqual(before, guiObservationSnapshot(t, previous.Profile)) || runner.registry.Starts() != 0 {
				t.Fatal("refusal published or launched a request")
			}
		})
	}
}

func assertRetainedCurrentRefusal(t *testing.T, kind string, err error) {
	t.Helper()
	if strings.HasPrefix(kind, "missing_") || kind == "no_result" {
		reason, pure := guiresume.GUIUpgradeResumeRefusalReason(err)
		if !pure || reason != guiresume.GUIUpgradeResumeIncomplete {
			t.Fatalf("incomplete evidence lost actionable refusal: %v", err)
		}
		return
	}
	switch kind {
	case "source_changed", "scope_changed":
		if !errors.Is(err, task.ErrRequestConflict) {
			t.Fatalf("existing source conflict was replaced: %v", err)
		}
	case "corrupt_result", "contradictory_proof":
		if !errors.Is(err, guiupgrade.ErrRecord) {
			t.Fatalf("corruption was hidden as refusal: %v", err)
		}
	default:
		reason, pure := guiresume.GUIUpgradeResumeRefusalReason(err)
		if !pure || reason != guiresume.GUIUpgradeResumeNotEligible {
			t.Fatalf("unsupported class lost actionable refusal: %v", err)
		}
	}
}

func TestRetainedCurrentContinuesItsOwnFailedNoNewSeed(t *testing.T) {
	f, runner, previous, _ := retainedCurrentFixture(t)
	var calls atomic.Int32
	var broadened atomic.Bool
	runner.child = func(_ context.Context, request guiupgrade.Request) (guiupgrade.Result, error) {
		if !request.NoNewNativeOperation || request.ExpectedOperation != "" {
			broadened.Store(true)
		}
		if calls.Add(1) == 1 {
			return upgradefixture.VerificationFailure(request, "verify_current_installation", false)
		}
		return upgradefixture.Reply(request, 0, "", "", false), nil
	}
	first, err := f.manager.ResumeRetainedGUIUpgradeCurrent(f.ctx, resumeCurrentInput(previous))
	if err != nil || first.ExitCode != 1 {
		t.Fatalf("first constrained refusal was lost: %+v %v", first, err)
	}
	second, err := f.manager.ResumeRetainedGUIUpgradeCurrent(f.ctx, resumeCurrentInput(previous))
	if err != nil || second.ExitCode != 0 || calls.Load() != 2 || broadened.Load() {
		t.Fatalf("NoNew continuation failed or broadened authority: exit=%d calls=%d err=%v", second.ExitCode, calls.Load(), err)
	}
	active, _, err := f.manager.slot.Active()
	if err != nil {
		t.Fatal(err)
	}
	assertRetainedCurrentPublished(t, previous, active)
}

func configureRetainedCurrentRefusal(t *testing.T, manager *Manager, previous guiupgrade.Request, result *guiupgrade.Result, input *guiresume.GUIUpgradeResumeCurrentRequest, kind string) {
	t.Helper()
	if strings.HasPrefix(kind, "missing_") {
		if err := os.Remove(manager.slot.File(previous, strings.TrimPrefix(kind, "missing_"))); err != nil {
			t.Fatal(err)
		}
		return
	}
	switch kind {
	case "no_result":
		if err := os.Remove(manager.slot.File(previous, "result.json")); err != nil {
			t.Fatal(err)
		}
		return
	case "corrupt_result":
		if err := os.WriteFile(manager.slot.File(previous, "result.json"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	case "contradictory_proof":
		if err := guijournal.WriteJSON(manager.slot.File(previous, "not_started"), guiupgrade.NotStartedProof{Invocation: previous.Invocation, ExitCode: 1}); err != nil {
			t.Fatal(err)
		}
		return
	case "source_changed":
		input.SavedSource.Executable += "-other"
		return
	case "scope_changed":
		input.ExpectedRoot += "-other"
		input.SavedSource.Context = input.ExpectedRoot
		return
	}
	configureRetainedCurrentResult(t, manager, previous, result, kind)
}

func configureRetainedCurrentResult(t *testing.T, manager *Manager, previous guiupgrade.Request, result *guiupgrade.Result, kind string) {
	t.Helper()
	var value guiupgrade.PublicResult
	if err := json.Unmarshal(result.Response, &value); err != nil {
		t.Fatal(err)
	}
	switch kind {
	case "preview_phase":
		value.Upgrade.Phase = "preview"
	case "wrong_exit":
		result.ExitCode = 3
	case "handoff":
		value.Upgrade.Supervisor.HandoffNeeded = true
	case "verified_root":
		value.Upgrade.Native.RootContextMatches = true
	case "verified_capabilities":
		value.Upgrade.Native.CapabilitiesVerified = true
	case "operation":
		result.OperationID = "upgrade-v1:" + strings.Repeat("c", 32)
		value.Upgrade.Supervisor.OperationID = result.OperationID
	}
	var err error
	result.Response, err = json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manager.slot.File(previous, "result.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}
