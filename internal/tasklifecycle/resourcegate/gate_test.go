package resourcegate

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	resourcemonitor "github.com/hishamkaram/delegation-layer/internal/resourceadmission/monitor"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/resourcefixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/resourcepressure"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/storefixture"
)

// An existing, partial, or symlinked task entry belongs to existing-task
// recovery: the gate must not sample or refuse it.
func TestResourceGateLeavesPresentTaskEntriesUngated(t *testing.T) {
	const id = "cccccccccccccccccccccccccccccccc"
	for name, create := range map[string]func(string) error{
		"partial directory": func(path string) error { return os.MkdirAll(path, 0o700) },
		"regular file":      func(path string) error { return os.WriteFile(path, nil, 0o600) },
		"dangling symlink":  func(path string) error { return os.Symlink(filepath.Join(filepath.Dir(path), "missing"), path) },
	} {
		t.Run(name, func(t *testing.T) {
			store := storefixture.NewStore(t)
			if err := os.MkdirAll(filepath.Join(store.Root, "tasks"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := create(filepath.Join(store.Root, "tasks", id)); err != nil {
				t.Fatal(err)
			}
			checker := resourcefixture.New(t, resourceadmission.Scope{}, nil)
			gate, err := Open(context.Background(), supervisorconfiguration.AdmissionSelection{}, Options{Resources: checker}, store, id)
			if gate != nil || err != nil || checker.Checks() != 0 || checker.Scopes() != 0 {
				t.Fatalf("present entry was gated: gate=%v err=%v checks=%d", gate, err, checker.Checks())
			}
		})
	}
}

func TestResourceGateRefusesOnlyWhileTaskEntryIsAbsent(t *testing.T) {
	const id = "dddddddddddddddddddddddddddddddd"
	store := storefixture.NewStore(t)
	checker := resourcefixture.New(t, resourceadmission.Scope{}, nil, resourcefixture.Pressure(time.Now()))
	gate, err := Open(context.Background(), supervisorconfiguration.AdmissionSelection{}, Options{Resources: checker}, store, id)
	if _, ok := resourcepressure.ResourcePressureRefusal(err); !ok || gate.Current() == nil || gate.Current().Status() != resourceadmission.StatusPressure {
		t.Fatalf("absent entry under pressure was not refused: gate=%v err=%v", gate, err)
	}
	if err = os.MkdirAll(filepath.Join(store.Root, "tasks", id), 0o700); err != nil {
		t.Fatal(err)
	}
	if err = gate.refusal(); err != nil {
		t.Fatalf("an entry that appeared before refusal was refused: %v", err)
	}
}

func TestResourceGateCPUObservationDoesNotRefuseAnEntryThatAppears(t *testing.T) {
	const id = "cdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcd"
	store := storefixture.NewStore(t)
	busy, total, fraction := 95.0, 100.0, 0.95
	assessment := resourceadmission.NewAssessment(time.Now(), resourceadmission.Scope{}, resourceadmission.Findings{
		Pressures: []resourceadmission.Pressure{{Metric: resourceadmission.MetricHostCPU, Basis: resourceadmission.BasisSustained}},
		HostCPU: &resourceadmission.HostCPUDiagnostics{
			CounterUnit: resourceadmission.CPUCounterTicks, BusyThreshold: 0.95, RequiredStreak: 3,
			Intervals: []resourceadmission.HostCPUInterval{{
				ElapsedMilliseconds: 1000, BusyDelta: &busy, TotalDelta: &total, BusyFraction: &fraction,
				Classification: resourceadmission.CPUIntervalHot,
			}},
		},
	})
	checker := resourcefixture.New(t, resourceadmission.Scope{}, func() {
		if err := os.MkdirAll(filepath.Join(store.Root, "tasks", id), 0o700); err != nil {
			t.Fatal(err)
		}
	}, assessment)
	gate, err := Open(context.Background(), supervisorconfiguration.AdmissionSelection{}, Options{Resources: checker}, store, id)
	if err != nil || checker.Checks() != 1 || gate.Current() == nil || gate.Current().HostCPUDiagnostics() == nil {
		t.Fatalf("appearing entry must keep existing-task flow and its observation: err=%v checks=%d gate=%+v", err, checker.Checks(), gate)
	}
}

// A task entry that appears after the initial check, while preparation runs,
// belongs to existing-task recovery: refresh must not read any metric for it.
func TestResourceGateRefreshLeavesEntryThatAppearedUngated(t *testing.T) {
	const id = "abababababababababababababababab"
	store := storefixture.NewStore(t)
	checker := resourcefixture.New(t, resourceadmission.Scope{}, nil, resourcefixture.Clear(time.Now().Add(-10*time.Second)))
	gate, err := Open(context.Background(), supervisorconfiguration.AdmissionSelection{}, Options{Resources: checker}, store, id)
	if err != nil {
		t.Fatal(err)
	}
	accepted := filepath.Join(store.Root, "tasks", id, "accepted")
	if err = os.MkdirAll(filepath.Dir(accepted), 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(accepted, []byte("work"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = gate.Refresh(context.Background(), supervisorref.SupervisorRef{}, supervisorconfiguration.AdmissionOptions{}); err != nil {
		t.Fatalf("refresh of an entry that appeared = %v", err)
	}
	if checker.Checks() != 1 || checker.Scopes() != 0 {
		t.Fatalf("refresh read resources for a present entry: checks=%d scopes=%d", checker.Checks(), checker.Scopes())
	}
	if data, readErr := os.ReadFile(accepted); readErr != nil || string(data) != "work" {
		t.Fatalf("present entry changed: %q %v", data, readErr)
	}
}

func TestResourceGateRefreshUsesFreshnessAndScope(t *testing.T) {
	const id = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	now := time.Now()
	for _, testCase := range []struct {
		name       string
		initial    resourceadmission.Assessment
		scope      resourceadmission.Scope
		wantChecks int
	}{
		{name: "fresh same scope reused", initial: resourcefixture.Clear(now), wantChecks: 1},
		{name: "stale assessment rechecked", initial: resourcefixture.Clear(now.Add(-10 * time.Second)), wantChecks: 2},
		{name: "changed target rechecked", initial: resourcefixture.Clear(now), scope: resourceadmission.Scope{TargetIdentity: "supervisor:7:t"}, wantChecks: 2},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			store := storefixture.NewStore(t)
			checker := resourcefixture.New(t, testCase.scope, nil, testCase.initial, resourcefixture.Pressure(time.Now()))
			gate, err := Open(context.Background(), supervisorconfiguration.AdmissionSelection{}, Options{Resources: checker}, store, id)
			if err != nil {
				t.Fatal(err)
			}
			err = gate.Refresh(context.Background(), supervisorref.SupervisorRef{}, supervisorconfiguration.AdmissionOptions{})
			if checker.Checks() != testCase.wantChecks || checker.Scopes() != 1 {
				t.Fatalf("refresh checks=%d scopes=%d, want %d checks and one scope", checker.Checks(), checker.Scopes(), testCase.wantChecks)
			}
			_, refused := resourcepressure.ResourcePressureRefusal(err)
			if refused != (testCase.wantChecks == 2) || (testCase.wantChecks == 1 && err != nil) {
				t.Fatalf("refresh refusal=%t err=%v", refused, err)
			}
			if testCase.wantChecks == 2 && gate.Current().Status() != resourceadmission.StatusPressure {
				t.Fatalf("refresh did not keep its latest assessment: %+v", gate.Current())
			}
		})
	}
}

func TestResourceGateRefreshDoesNotReuseAnotherGuardSelection(t *testing.T) {
	store := storefixture.NewStore(t)
	off := resourceadmission.GuardPolicy{DisableCPU: true, DisableMemory: true}
	assessment, err := resourcemonitor.NewChecker(off).Check(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	checker := resourcefixture.New(t, resourceadmission.Scope{}, nil, resourcefixture.Clear(time.Now()))
	gate, err := Open(context.Background(), supervisorconfiguration.AdmissionSelection{}, Options{Resources: checker, Initial: Initial{assessment: &assessment}}, store, "cccccccccccccccccccccccccccccccc")
	if err != nil {
		t.Fatal(err)
	}
	if err = gate.Refresh(context.Background(), supervisorref.SupervisorRef{}, supervisorconfiguration.AdmissionOptions{}); err != nil {
		t.Fatal(err)
	}
	if checker.Checks() != 1 || checker.Scopes() != 1 {
		t.Fatalf("another policy was reused: checks=%d scopes=%d", checker.Checks(), checker.Scopes())
	}
	if gate.Current().Policy() != (resourceadmission.GuardPolicy{}) {
		t.Fatal("refresh retained old policy")
	}
}
