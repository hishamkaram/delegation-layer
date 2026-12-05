package gatewaycommand

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

type resumeEvents struct {
	mu    sync.Mutex
	names []string
}

func (e *resumeEvents) add(name string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.names = append(e.names, name)
}

func (e *resumeEvents) snapshot() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.names)
}

type resumeNative struct {
	NativeInstallation
	events     *resumeEvents
	inspectErr error
}

func (n resumeNative) Verify(ctx context.Context, root, expected string) error {
	n.events.add("verify")
	return n.NativeInstallation.Verify(ctx, root, expected)
}

func (n resumeNative) Inspect(ctx context.Context, root, expected string) (NativeTransition, error) {
	n.events.add("inspect")
	if n.inspectErr != nil {
		return NativeTransition{}, n.inspectErr
	}
	return n.NativeInstallation.Inspect(ctx, root, expected)
}

func (n resumeNative) Ensure(ctx context.Context, root, expected string, transition NativeTransition) (NativeTransition, error) {
	n.events.add("ensure")
	return n.NativeInstallation.Ensure(ctx, root, expected, transition)
}

func (n resumeNative) VerifyReady(ctx context.Context, root, expected string) error {
	n.events.add("verify_ready")
	return n.NativeInstallation.VerifyReady(ctx, root, expected)
}

type resumeClient struct {
	Client
	events *resumeEvents
}

func (c resumeClient) MigrateProfile(ctx context.Context, options deviceclient.ProfileMigrationOptions) (deviceclient.ProfileMigrationPreview, error) {
	c.events.add("migrate")
	return c.Client.MigrateProfile(ctx, options)
}

func (c resumeClient) UpdateInstallationSelection(ctx context.Context, profile string, expected, selected deviceclient.InstallationSelection) error {
	c.events.add("cas")
	return c.Client.UpdateInstallationSelection(ctx, profile, expected, selected)
}

type resumeServices struct {
	ServiceFactory
	events *resumeEvents
}

func (s resumeServices) Open(profile, executable string) (Service, error) {
	service, err := s.ServiceFactory.Open(profile, executable)
	if err != nil {
		return nil, err
	}
	return resumeService{Service: service, events: s.events}, nil
}

type resumeService struct {
	Service
	events *resumeEvents
}

func (s resumeService) Uninstall(ctx context.Context) (gatewayservice.Status, error) {
	s.events.add("uninstall")
	return s.Service.Uninstall(ctx)
}

func (s resumeService) Install(ctx context.Context) (gatewayservice.Status, error) {
	s.events.add("install")
	return s.Service.Install(ctx)
}

func (s resumeService) Start(ctx context.Context) (gatewayservice.Status, error) {
	s.events.add("start")
	return s.Service.Start(ctx)
}

func seedRetainedCurrentCommand(t *testing.T, f *upgradeFixture) gatewayservice.GUIUpgradeRequest {
	t.Helper()
	request := gatewayservice.GUIUpgradeRequest{Version: 1, Invocation: strings.Repeat("a", 32), Profile: f.profile, Root: f.root, ExpectedRoot: f.rootToken, SavedSource: gatewayservice.GUIUpgradeSource{Executable: f.oldExecutable, Root: f.root, Context: f.rootToken}, Executable: f.newExecutable, RuntimePATH: "/recorded/runtime/path", PATHSource: "invoking_user", Accepted: true, Deadline: time.Now().Add(-time.Hour).UTC()}
	slot := filepath.Join(f.profile, ".gui-upgrade")
	record := filepath.Join(slot, request.Invocation)
	if err := os.MkdirAll(record, 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	writeResumeFixtureRecord(t, filepath.Join(record, "request.json"), data)
	ref, err := json.Marshal(struct {
		Invocation string `json:"invocation"`
	}{request.Invocation})
	if err != nil {
		t.Fatal(err)
	}
	writeResumeFixtureRecord(t, filepath.Join(slot, "active.json"), ref)
	for _, marker := range []string{"attempted", "claim", "joined", "cleaned"} {
		writeResumeFixtureRecord(t, filepath.Join(record, marker), ref)
	}
	reply := Response{SchemaVersion: 1, Command: "gateway", Action: "upgrade", Profile: f.profile, Failure: "gateway_operation_failed", NextAction: "inspect_same_profile", Upgrade: &UpgradeObservation{Phase: "supervisor_transition"}}
	payload, err := json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	result := gatewayservice.GUIUpgradeResult{Version: 1, Invocation: request.Invocation, ExitCode: 1, Response: payload}
	data, err = json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	writeResumeFixtureRecord(t, filepath.Join(record, "result.json"), data)
	return request
}

func writeResumeFixtureRecord(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func runRetainedCurrentCommand(t *testing.T, f *upgradeFixture) (Response, int) {
	t.Helper()
	var output, diagnostic bytes.Buffer
	code := Run(boundedTestContext(t), Arguments{Action: "upgrade", Profile: f.profile, AcceptExecutionPolicyRemoval: true, ResumeRetainedCurrent: true}, f.root, true, &output, &diagnostic, f.dependencies)
	var response Response
	if err := json.Unmarshal(output.Bytes(), &response); err != nil {
		t.Fatalf("resume JSON invalid: %v", err)
	}
	if bytes.Contains(output.Bytes(), []byte(f.rootToken)) {
		t.Fatal("resume echoed root context")
	}
	return response, code
}

func TestRetainedCurrentUnsupportedFrontendRefusesWithoutFallback(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("production non-Darwin frontend branch")
	}
	f := newUpgradeFixture(t)
	before := upgradeTreeSnapshot(t, f.profile)
	response, code := runRetainedCurrentCommand(t, f)
	if code != 1 || response.Failure != "gateway_upgrade_resume_unsupported" || response.NextAction != "inspect_same_profile" {
		t.Fatalf("unsupported frontend misdiagnosed: %s %s exit=%d", response.Failure, response.NextAction, code)
	}
	if !reflect.DeepEqual(before, upgradeTreeSnapshot(t, f.profile)) || f.native.ensures != 0 || len(f.services.calls) != 0 {
		t.Fatal("unsupported frontend fell back to effecting upgrade")
	}
	var output, diagnostic bytes.Buffer
	response.guiExitCode = &code
	if present(response, nil, false, &output, &diagnostic) != 0 || !strings.Contains(diagnostic.String(), "Retained GUI upgrade recovery is supported only on macOS.") {
		t.Fatal("unsupported frontend human meaning missing")
	}
}

func TestRetainedCurrentTargetRefusalsUseActualOwnerAndBoundedPresentation(t *testing.T) {
	for _, kind := range []string{"missing", "canonical_changed"} {
		t.Run(kind, func(t *testing.T) {
			f := newUpgradeFixture(t)
			seedRetainedCurrentCommand(t, f)
			f.dependencies.GUIUpgradeResume = f.gui.manager
			failure, summary := configureCommandTargetRefusal(t, f, kind)
			before := upgradeTreeSnapshot(t, f.profile)
			response, code := runRetainedCurrentCommand(t, f)
			if code != 1 || response.Failure != failure || response.NextAction != "inspect_same_profile" || response.SourceConflict != nil {
				t.Fatalf("target refusal mapping incorrect: %+v exit=%d", response, code)
			}
			if !reflect.DeepEqual(before, upgradeTreeSnapshot(t, f.profile)) || f.native.ensures != 0 || len(f.services.calls) != 0 || f.gui.starts != 0 {
				t.Fatal("target refusal changed journal/source or launched effects")
			}
			assertTargetRefusalPresentation(t, response, code, summary, f.newExecutable)
		})
	}
}

func configureCommandTargetRefusal(t *testing.T, f *upgradeFixture, kind string) (string, string) {
	t.Helper()
	frontend := filepath.Join(t.TempDir(), "side-frontend")
	if err := os.WriteFile(frontend, []byte("#!/bin/sh\nexit 64\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	f.dependencies.Executable = frontend
	if err := os.Remove(f.newExecutable); err != nil {
		t.Fatal(err)
	}
	if kind == "canonical_changed" {
		if err := os.Symlink(frontend, f.newExecutable); err != nil {
			t.Fatal(err)
		}
		return "gateway_upgrade_target_changed", "The selected GUI upgrade executable no longer resolves to its recorded path."
	}
	return "gateway_upgrade_target_unavailable", "The selected GUI upgrade executable could not be located or validated."
}

func assertTargetRefusalPresentation(t *testing.T, response Response, code int, summary, privateTarget string) {
	t.Helper()
	var output, diagnostic bytes.Buffer
	response.guiExitCode = &code
	if present(response, nil, false, &output, &diagnostic) != 0 || !strings.Contains(diagnostic.String(), summary) {
		t.Fatal("transported target refusal human meaning missing")
	}
	if strings.Contains(diagnostic.String(), privateTarget) {
		t.Fatal("target refusal diagnostic echoed path")
	}
}

func TestGUIUpgradeTargetAndUnsupportedProjectionRequiresPureConsistentGraphs(t *testing.T) {
	unavailable := gatewayservice.NewGUIUpgradeTargetError(gatewayservice.GUIUpgradeTargetUnavailable, os.ErrNotExist)
	changed := gatewayservice.NewGUIUpgradeTargetError(gatewayservice.GUIUpgradeTargetChanged, nil)
	unsupported := gatewayservice.NewGUIUpgradeResumeRefusal(gatewayservice.GUIUpgradeResumeUnsupported)
	for _, test := range []struct {
		name    string
		err     error
		failure string
	}{
		{"unavailable", unavailable, "gateway_upgrade_target_unavailable"},
		{"changed", changed, "gateway_upgrade_target_changed"},
		{"unsupported", unsupported, "gateway_upgrade_resume_unsupported"},
		{"same target join", errors.Join(unavailable, unavailable), "gateway_upgrade_target_unavailable"},
		{"same unsupported join", errors.Join(unsupported, unsupported), "gateway_upgrade_resume_unsupported"},
		{"different target join", errors.Join(unavailable, changed), "gateway_upgrade_record_invalid"},
		{"record fault", errors.Join(unavailable, gatewayservice.ErrGUIUpgradeRecord), "gateway_upgrade_record_invalid"},
		{"bare missing fault", errors.Join(unavailable, os.ErrNotExist), "gateway_upgrade_record_invalid"},
		{"I/O fault", errors.Join(unavailable, errors.New("/private/canary I/O fault")), "gateway_upgrade_record_invalid"},
		{"context fault", errors.Join(unavailable, context.Canceled), "gateway_upgrade_record_invalid"},
		{"unsupported context fault", errors.Join(unsupported, context.Canceled), ""},
		{"unsupported record fault", errors.Join(unsupported, gatewayservice.ErrGUIUpgradeRecord), "gateway_upgrade_record_invalid"},
	} {
		t.Run(test.name, func(t *testing.T) {
			failure, next, code := publicError(test.err)
			if test.failure != "" && (failure != test.failure || next == "" || code != 1) {
				t.Fatalf("wrong graph projection: %s %s exit=%d", failure, next, code)
			}
			if test.failure == "" && failure == "gateway_upgrade_resume_unsupported" {
				t.Fatal("mixed fault hidden by unsupported refusal")
			}
			var output, diagnostic bytes.Buffer
			present(Response{Action: "upgrade"}, test.err, false, &output, &diagnostic)
			if strings.Contains(diagnostic.String(), "/private/canary") {
				t.Fatal("underlying target cause echoed")
			}
		})
	}
}

func TestRetainedCurrentChildRequiresFreshReadinessWithoutEnsure(t *testing.T) {
	for _, kind := range []string{"ready", "readiness_fault", "pending", "handoff", "inspect_fault", "post_cas_service_failure"} {
		t.Run(kind, func(t *testing.T) {
			f := newUpgradeFixture(t)
			original := seedRetainedCurrentCommand(t, f)
			events := &resumeEvents{}
			f.dependencies.Client = resumeClient{Client: f.client, events: events}
			f.dependencies.Services = resumeServices{ServiceFactory: f.services, events: events}
			native := resumeNative{NativeInstallation: f.native, events: events}
			if kind == "inspect_fault" {
				native.inspectErr = errors.New("controlled inspect fault")
			}
			f.dependencies.NativeInstallation = native
			f.dependencies.GUIUpgradeResume = f.gui.manager
			frontend := filepath.Join(t.TempDir(), "side-frontend")
			if err := os.WriteFile(frontend, []byte("#!/bin/sh\nexit 64\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			f.dependencies.Executable = frontend
			configureRetainedCurrentNative(f, kind)
			before := upgradeTreeSnapshot(t, f.profile)
			response, code := runRetainedCurrentCommand(t, f)
			assertRetainedCurrentChildOutcome(t, f, response, code, kind, events.snapshot())
			assertRetainedCurrentSDKBoundary(t, f, before, kind)
			assertRetainedCurrentChildPins(t, f, original)
			assertRetainedCurrentAfterCASRetry(t, f, kind)
			f.assertPreserved(t)
		})
	}
}

func assertRetainedCurrentChildPins(t *testing.T, f *upgradeFixture, original gatewayservice.GUIUpgradeRequest) {
	t.Helper()
	f.gui.mu.Lock()
	requests := slices.Clone(f.gui.requests)
	f.gui.mu.Unlock()
	for _, request := range requests {
		if !request.NoNewNativeOperation || request.ExpectedOperation != "" || request.Executable != original.Executable || request.RuntimePATH != original.RuntimePATH {
			t.Fatalf("child broadened retained intent: %+v", request)
		}
	}
}

func assertRetainedCurrentAfterCASRetry(t *testing.T, f *upgradeFixture, kind string) {
	t.Helper()
	if kind != "post_cas_service_failure" {
		return
	}
	_, retryCode := runRetainedCurrentCommand(t, f)
	if retryCode != 0 || f.native.ensures != 0 {
		t.Fatalf("same frontend could not resume after source CAS: exit=%d ensures=%d", retryCode, f.native.ensures)
	}
}

func configureRetainedCurrentNative(f *upgradeFixture, kind string) {
	switch kind {
	case "readiness_fault":
		f.native.readyErr = ErrInstallationMigrationRequired
	case "pending":
		f.native.transition = NativeTransition{OperationID: "upgrade-v1:" + strings.Repeat("c", 32), Phase: "awaiting_installation", Pending: true}
	case "handoff":
		f.native.transition = NativeTransition{HandoffNeeded: true}
	case "post_cas_service_failure":
		f.services.fault = "start"
	}
}

func assertRetainedCurrentChildOutcome(t *testing.T, f *upgradeFixture, response Response, code int, kind string, events []string) {
	t.Helper()
	if f.native.ensures != 0 || slices.Contains(events, "ensure") {
		t.Fatal("retained-current replayed Native Ensure")
	}
	want := []string{"uninstall", "verify", "inspect"}
	switch kind {
	case "ready", "post_cas_service_failure":
		want = append(want, "verify_ready", "migrate", "cas", "install", "start")
	case "readiness_fault":
		want = append(want, "verify_ready")
	}
	if !slices.Equal(events, want) {
		t.Fatalf("fresh readiness/CAS/service ordering changed: got=%v want=%v", events, want)
	}
	assertRetainedCurrentReadinessPresentation(t, response, code, kind)
	if kind == "ready" {
		if code != 0 || !response.Upgrade.DeviceIdentityPreserved || !response.Upgrade.ServiceRestarted {
			t.Fatalf("ready resume failed: %+v exit=%d", response, code)
		}
	} else if code != 1 {
		t.Fatalf("failed readiness/operation was accepted: %+v exit=%d", response, code)
	}
}

func assertRetainedCurrentReadinessPresentation(t *testing.T, response Response, code int, kind string) {
	t.Helper()
	if kind == "pending" || kind == "handoff" {
		if response.Failure != "gateway_native_readiness_required" || response.NextAction != "inspect_same_profile" || code != 1 {
			t.Fatalf("known readiness refusal mislabeled: failure=%s next=%s exit=%d", response.Failure, response.NextAction, code)
		}
		var human, diagnostic bytes.Buffer
		response.guiExitCode = &code
		if present(response, nil, false, &human, &diagnostic) != 0 || !strings.Contains(diagnostic.String(), "gateway_native_readiness_required") || !strings.Contains(diagnostic.String(), "Native readiness requires inspection") {
			t.Fatal("transported child readiness refusal lost human meaning")
		}
	}
}

func TestNativeReadinessRefusalPreservesConflictWithoutMaskingMixedFaults(t *testing.T) {
	for _, transition := range []NativeTransition{{Pending: true}, {HandoffNeeded: true}} {
		_, err := constrainNativeTransition(true, transition, nil)
		if !errors.Is(err, task.ErrRequestConflict) {
			t.Fatal("readiness refusal lost conflict identity")
		}
		for _, extra := range []error{nil, errors.New("controlled I/O fault"), context.Canceled, task.ErrRequestConflict} {
			joined := errors.Join(err, extra)
			failure, next, code := publicError(joined)
			if extra == nil {
				if failure != "gateway_native_readiness_required" || next != "inspect_same_profile" || code != 1 {
					t.Fatalf("known readiness mapping lost: %s %s %d", failure, next, code)
				}
			} else if failure == "gateway_native_readiness_required" {
				t.Fatal("readiness refusal masked mixed fault")
			}
		}
		var output, diagnostic bytes.Buffer
		if present(Response{Action: "upgrade"}, err, false, &output, &diagnostic) != 1 || !strings.Contains(diagnostic.String(), "Native readiness requires inspection") {
			t.Fatal("bounded readiness human summary missing")
		}
		fault := errors.New("controlled inspect fault")
		_, mixed := constrainNativeTransition(true, transition, fault)
		if nativeReadinessRequiredOnly(mixed) || !errors.Is(mixed, fault) {
			t.Fatal("Inspect fault relabeled as proven readiness refusal")
		}
	}
}

func assertRetainedCurrentSDKBoundary(t *testing.T, f *upgradeFixture, before map[string][]byte, kind string) {
	t.Helper()
	if kind == "ready" || kind == "post_cas_service_failure" {
		return
	}
	after := upgradeTreeSnapshot(t, f.profile)
	path := filepath.Join(f.profile, "profile.json")
	if !bytes.Equal(before[path], after[path]) {
		t.Fatal("failed readiness changed SDK profile/source")
	}
	for _, call := range f.services.calls {
		if call.action == "install" || call.action == "start" {
			t.Fatal("failed readiness installed or started connector")
		}
	}
}

func TestRetainedCurrentRefusalCodesUseOnlyPureConsistentGraphs(t *testing.T) {
	absent := gatewayservice.NewGUIUpgradeResumeRefusal(gatewayservice.GUIUpgradeResumeAbsent)
	incomplete := gatewayservice.NewGUIUpgradeResumeRefusal(gatewayservice.GUIUpgradeResumeIncomplete)
	for _, test := range []struct {
		name    string
		err     error
		failure string
	}{
		{"absent", absent, "gateway_upgrade_resume_absent"},
		{"incomplete", incomplete, "gateway_upgrade_resume_incomplete"},
		{"not eligible", gatewayservice.NewGUIUpgradeResumeRefusal(gatewayservice.GUIUpgradeResumeNotEligible), "gateway_upgrade_resume_not_eligible"},
		{"same join", errors.Join(absent, absent), "gateway_upgrade_resume_absent"},
		{"different join", errors.Join(absent, incomplete), ""},
		{"record fault", errors.Join(absent, gatewayservice.ErrGUIUpgradeRecord), "gateway_upgrade_record_invalid"},
		{"context fault", errors.Join(absent, context.Canceled), ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			failure, next, code := publicError(test.err)
			if test.failure != "" && (failure != test.failure || code != 1) {
				t.Fatalf("wrong refusal/fault mapping: %s %d", failure, code)
			}
			if test.failure == "" && strings.HasPrefix(failure, "gateway_upgrade_resume_") {
				t.Fatal("mixed fault hidden by refusal")
			}
			if strings.HasPrefix(failure, "gateway_upgrade_resume_") && next != "inspect_same_profile" {
				t.Fatal("refusal gained retry authority")
			}
			var output, diagnostic bytes.Buffer
			present(Response{Action: "upgrade"}, test.err, false, &output, &diagnostic)
			if test.name == "absent" && !strings.Contains(diagnostic.String(), "no retained GUI upgrade is available") {
				t.Fatal("human refusal summary missing")
			}
		})
	}
}
