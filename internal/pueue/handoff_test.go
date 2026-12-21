package pueue

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
)

func TestScheduledPrivateMaintenanceTransfersPersistedWakeToProcessLauncher(t *testing.T) {
	t.Run("canceled caller", func(t *testing.T) {
		testScheduledPrivateMaintenanceTransfersPersistedWakeToProcessLauncher(t, false)
	})
	t.Run("expired caller", func(t *testing.T) {
		testScheduledPrivateMaintenanceTransfersPersistedWakeToProcessLauncher(t, true)
	})
}

func testScheduledPrivateMaintenanceTransfersPersistedWakeToProcessLauncher(t *testing.T, expired bool) {
	t.Helper()
	fixture, client := newMaintenanceProbeFixture(t)
	client.options.SuccessfulCleanupAuthorizer = privateTerminalTriggerCleanupAuthorizer
	client.options.ControlOwnerExecutable = filepath.Join(fixture.StateRoot, "delegate-run")
	type launch struct {
		executable string
		root       string
	}
	launched := make(chan launch, 1)
	client.options.PrivateMaintenanceLauncher = func(launchContext context.Context, executable, root string, _ []string) error {
		if err := launchContext.Err(); err != nil {
			t.Fatalf("maintenance launcher received canceled context: %v", err)
		}
		launched <- launch{executable: executable, root: root}
		return nil
	}
	if err := RequestPrivateQueueMaintenance(t.Context(), fixture.StateRoot); err != nil {
		t.Fatal(err)
	}
	callerContext := privateMaintenanceDoneCallerContext(t, expired)
	if callerContext.Err() == nil {
		t.Fatal("maintenance caller context is unexpectedly live")
	}
	if !client.ScheduleRequestedPrivateQueueMaintenance(callerContext) {
		t.Fatal("private maintenance process was not scheduled")
	}
	select {
	case got := <-launched:
		if got.executable != client.options.ControlOwnerExecutable || got.root != fixture.StateRoot {
			t.Fatalf("maintenance launch=%+v", got)
		}
	default:
		t.Fatal("maintenance launcher was not called")
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	pending, err := PrivateQueueMaintenanceRetryNeeded(fixture.StateRoot)
	if err != nil || !pending {
		t.Fatalf("transferred wake pending=%t err=%v", pending, err)
	}
}

func privateMaintenanceDoneCallerContext(t *testing.T, expired bool) context.Context {
	t.Helper()
	if expired {
		callerContext, cancelCaller := context.WithDeadline(t.Context(), time.Unix(0, 0))
		t.Cleanup(cancelCaller)
		return callerContext
	}
	callerContext, cancelCaller := context.WithCancel(t.Context())
	cancelCaller()
	return callerContext
}

func TestScheduledPrivateMaintenanceRetainsWakeWhenProcessLaunchFails(t *testing.T) {
	fixture, client := newMaintenanceProbeFixture(t)
	client.options.SuccessfulCleanupAuthorizer = privateTerminalTriggerCleanupAuthorizer
	client.options.PrivateMaintenanceLauncher = func(context.Context, string, string, []string) error {
		return errors.New("injected launch failure")
	}
	if err := RequestPrivateQueueMaintenance(t.Context(), fixture.StateRoot); err != nil {
		t.Fatal(err)
	}
	if client.ScheduleRequestedPrivateQueueMaintenance(t.Context()) {
		t.Fatal("failed maintenance process launch was reported as scheduled")
	}
	pending, err := PrivateQueueMaintenanceRetryNeeded(fixture.StateRoot)
	if err != nil || !pending {
		t.Fatalf("failed launch wake pending=%t err=%v", pending, err)
	}
}

func TestMaintenanceHandoffRetainsSelectedEnvironment(t *testing.T) {
	t.Setenv("LANG", "issue91-caller")
	for _, test := range []struct {
		name        string
		environment []string
		want        string
	}{
		{name: "default", want: "issue91-caller"},
		{name: "empty", environment: []string{}},
		{name: "selected", environment: []string{"LANG=issue91-selected"}, want: "issue91-selected"},
	} {
		t.Run(test.name, func(t *testing.T) {
			owned := slices.Clone(test.environment)
			received := handOffMaintenance(t, Options{PrivateMaintenanceEnvironment: owned})
			if received == nil || pathcontext.Value(received, "LANG") != test.want {
				t.Fatal("maintenance handoff did not retain the selected environment")
			}
			if !slices.Equal(owned, test.environment) {
				t.Fatal("maintenance callback changed the owner's environment")
			}
		})
	}
}

func TestMaintenanceHandoffIgnoresControlEnvironment(t *testing.T) {
	t.Setenv("LANG", "issue91-caller")
	received := handOffMaintenance(t, Options{Environment: []string{"LANG=issue91-control"}})
	if got := pathcontext.Value(received, "LANG"); got != "issue91-caller" {
		t.Fatalf("maintenance handoff used the control environment: LANG=%q", got)
	}
}

func TestNormalizeOptionsOwnsMaintenanceEnvironment(t *testing.T) {
	selected := []string{"LANG=issue91-selected"}
	normalized, err := normalizeOptions(Options{PrivateMaintenanceEnvironment: selected})
	if err != nil {
		t.Fatal(err)
	}
	selected[0] = "LANG=mutated-after-normalize"
	if got := pathcontext.Value(normalized.PrivateMaintenanceEnvironment, "LANG"); got != "issue91-selected" {
		t.Fatalf("normalized maintenance environment aliases caller input: LANG=%q", got)
	}
	empty, err := normalizeOptions(Options{PrivateMaintenanceEnvironment: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	if empty.PrivateMaintenanceEnvironment == nil || len(empty.PrivateMaintenanceEnvironment) != 0 {
		t.Fatal("explicit empty maintenance environment changed meaning")
	}
	unset, err := normalizeOptions(Options{})
	if err != nil {
		t.Fatal(err)
	}
	if unset.PrivateMaintenanceEnvironment != nil {
		t.Fatal("absent maintenance environment became an explicit selection")
	}
}

// handOffMaintenance persists one maintenance wake, schedules it through the
// production handoff, and returns the environment the launcher received. The
// launcher mutates its copy to prove the handoff does not share owner state.
func handOffMaintenance(t *testing.T, options Options) []string {
	t.Helper()
	fixture, client := newMaintenanceProbeFixture(t)
	client.options.SuccessfulCleanupAuthorizer = privateTerminalTriggerCleanupAuthorizer
	client.options.Environment = options.Environment
	client.options.PrivateMaintenanceEnvironment = options.PrivateMaintenanceEnvironment
	calls := 0
	var received []string
	client.options.PrivateMaintenanceLauncher = func(_ context.Context, _, _ string, environment []string) error {
		calls++
		received = slices.Clone(environment)
		if len(environment) != 0 {
			environment[0] = "LANG=callback-mutated"
		}
		return nil
	}
	if err := RequestPrivateQueueMaintenance(t.Context(), fixture.StateRoot); err != nil {
		t.Fatal(err)
	}
	if !client.ScheduleRequestedPrivateQueueMaintenance(t.Context()) || calls != 1 {
		t.Fatal("persisted maintenance wake was not handed off once")
	}
	return received
}
