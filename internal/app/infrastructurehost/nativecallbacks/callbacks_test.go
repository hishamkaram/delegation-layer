package nativecallbacks

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/migrationqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/queuecleanup"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	queueprocess "github.com/hishamkaram/delegation-layer/internal/supervisor/queuemaintenance/process"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// Some callbacks have identical signatures; compilation cannot detect a swap
// between migration authorization and terminal evidence preparation.
func TestNativeInfrastructureCallbacksWireCanonicalFunctions(t *testing.T) {
	callbacks := Default()
	for name, same := range map[string]bool{
		"maintenance": reflect.ValueOf(callbacks.MaintenanceLaunch).Pointer() == reflect.ValueOf(queueprocess.LaunchQueueMaintenanceOwnerWithEnvironment).Pointer(),
		"cleanup":     reflect.ValueOf(callbacks.SuccessfulCleanup).Pointer() == reflect.ValueOf(queuecleanup.AuthorizeSuccessful).Pointer(),
		"evidence":    reflect.ValueOf(callbacks.TerminalEvidence).Pointer() == reflect.ValueOf(queuecleanup.PrepareTerminal).Pointer(),
		"custody":     reflect.ValueOf(callbacks.TerminalCustody).Pointer() == reflect.ValueOf(queuecleanup.ReleaseCustody).Pointer(),
		"migration":   reflect.ValueOf(callbacks.MigrationAuthorization).Pointer() == reflect.ValueOf(migrationqueue.Authorize).Pointer(),
	} {
		if !same {
			t.Errorf("native %s callback changed its lifecycle owner", name)
		}
	}
}

func TestDefaultSupervisorCallbacksPreservesInjectedOptions(t *testing.T) {
	var calls [6]int
	options := pueue.Options{
		ObservationTimeout: 17 * time.Second, WaitForPendingClose: true,
		ControlOwnerExecutable: "/injected/owner", Environment: []string{"CONTROL=1"}, PrivateMaintenanceEnvironment: []string{"MAINTENANCE=2"},
		PrivateMaintenanceLauncher: func(context.Context, string, string, []string) error { calls[0]++; return nil },
		SuccessfulCleanupAuthorizer: func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) (pueue.PrivateQueueCleanupPlan, error) {
			calls[1]++
			return pueue.PrivateQueueCleanupPlan{}, nil
		},
		PrivateTerminalEvidencePreparer: func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) error {
			calls[2]++
			return nil
		},
		PrivateTerminalCustodyReleaser: func(context.Context, string, supervisorref.SupervisorRef, pueue.PrivateTerminalCustodyScope) error {
			calls[3]++
			return nil
		},
		PrivateMigrationAuthorizer: func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) error {
			calls[4]++
			return nil
		},
		Observer: func(queueprotocol.CommandEvent) { calls[5]++ },
	}
	got := Default().ApplyTo(options)
	if got.ObservationTimeout != options.ObservationTimeout || !got.WaitForPendingClose || got.ControlOwnerExecutable != options.ControlOwnerExecutable || !slices.Equal(got.Environment, options.Environment) || !slices.Equal(got.PrivateMaintenanceEnvironment, options.PrivateMaintenanceEnvironment) {
		t.Fatal("default callbacks changed injected options")
	}
	invokeInjectedSupervisorCallbacks(t, got)
	if calls != [6]int{1, 1, 1, 1, 1, 1} {
		t.Fatalf("custom callback calls = %v", calls)
	}
}

func invokeInjectedSupervisorCallbacks(t *testing.T, options pueue.Options) {
	t.Helper()
	ctx := t.Context()
	if err := options.PrivateMaintenanceLauncher(ctx, "", "", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := options.SuccessfulCleanupAuthorizer(ctx, "", supervisorref.SupervisorRef{}, nil); err != nil {
		t.Fatal(err)
	}
	if err := options.PrivateTerminalEvidencePreparer(ctx, "", supervisorref.SupervisorRef{}, nil); err != nil {
		t.Fatal(err)
	}
	if err := options.PrivateTerminalCustodyReleaser(ctx, "", supervisorref.SupervisorRef{}, pueue.PrivateTerminalCustodyScope{}); err != nil {
		t.Fatal(err)
	}
	if err := options.PrivateMigrationAuthorizer(ctx, "", supervisorref.SupervisorRef{}, nil); err != nil {
		t.Fatal(err)
	}
	options.Observer(queueprotocol.CommandEvent{})
}

func TestDefaultSupervisorCallbacksLeavesMaintenanceUnsetWithoutOwner(t *testing.T) {
	options := Default().ApplyTo(pueue.Options{})
	if options.PrivateMaintenanceLauncher != nil || options.ControlOwnerExecutable != "" {
		t.Fatal("default callbacks discovered a maintenance owner")
	}
	if options.SuccessfulCleanupAuthorizer == nil || options.PrivateTerminalEvidencePreparer == nil || options.PrivateTerminalCustodyReleaser == nil || options.PrivateMigrationAuthorizer == nil {
		t.Fatal("default callbacks omitted app policies")
	}
}
