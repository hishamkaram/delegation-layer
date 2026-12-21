package infrastructurehost

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/hostoptions"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/outsidehost"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/restartcustody"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/hostfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/retainedfault"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/savedfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartview"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/waitcustody"
	supervisorfixturestore "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/store"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestRuntimeRestartEstablishmentFencesBothApplicationCallbacks(t *testing.T) {
	fixture := savedfixture.New(t, infrabinding.SavedBindingTaskMetadata, true)
	base := filepath.Join(fixture.Store.Root, ".supervisor")
	if err := os.Mkdir(base, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	// Historical journal data only; no process, daemon, or restart is created.
	from, err := infrarestart.FormatRuntimeRestartReference(infrarestart.RuntimeRestartReference{RootID: fixture.Store.RootID, Startup: infrastartup.StartupReference{Sequence: 1, Epoch: strings.Repeat("1", 32), IntentSHA256: strings.Repeat("a", 64)}})
	if err != nil {
		t.Fatal(err)
	}
	data, err := controlrecord.MarshalCanonical(struct {
		SchemaVersion int `json:"schema_version"`
		Restart       struct {
			From            string                      `json:"from"`
			Binding         supervisorref.SupervisorRef `json:"binding"`
			Phase           string                      `json:"phase"`
			OldPID          int                         `json:"old_pid"`
			OldProcessStart string                      `json:"old_process_start"`
		} `json:"runtime_restart"`
	}{SchemaVersion: task.SchemaVersion, Restart: struct {
		From            string                      `json:"from"`
		Binding         supervisorref.SupervisorRef `json:"binding"`
		Phase           string                      `json:"phase"`
		OldPID          int                         `json:"old_pid"`
		OldProcessStart string                      `json:"old_process_start"`
	}{From: from, Binding: fixture.Binding, Phase: "requested", OldPID: 101, OldProcessStart: "recorded-only"}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(base, "bootstrap.pending")
	testfile.Write(t, path, data)
	if pending, readErr := restartview.Pending(t.Context(), fixture.Store.Root); readErr != nil || !pending {
		t.Fatalf("invalid historical fence fixture: pending=%t err=%v", pending, readErr)
	}
	before := supervisorfixturestore.SnapshotStore(t, fixture.Store.Root)
	host := Host{}
	if err = host.ValidateEstablishment(t.Context(), fixture.Store, infrastartup.InitialOperation{}); !errors.Is(err, restartstate.ErrPrivateRuntimeRestartPending) {
		t.Fatalf("resident callback ignored runtime fence: %v", err)
	}
	outside := outsidehost.New("/must-not-resolve/delegate-run", infrastartup.InitialOperation{})
	if _, err = outside.PrepareOutsideRunner(t.Context(), fixture.Store); !errors.Is(err, restartstate.ErrPrivateRuntimeRestartPending) {
		t.Fatalf("outside callback reached runner selection during restart: %v", err)
	}
	if !maps.Equal(before, supervisorfixturestore.SnapshotStore(t, fixture.Store.Root)) {
		t.Fatal("refused establishment changed retained state")
	}
	testfile.Write(t, path, []byte("{broken"))
	before = supervisorfixturestore.SnapshotStore(t, fixture.Store.Root)
	if err = host.ValidateEstablishment(t.Context(), fixture.Store, infrastartup.InitialOperation{}); err == nil {
		t.Fatal("unreadable restart record granted establishment")
	}
	if !maps.Equal(before, supervisorfixturestore.SnapshotStore(t, fixture.Store.Root)) {
		t.Fatal("unreadable evidence was repaired or removed")
	}
}

func TestRuntimeRestartPurposeValidationNeverFabricatesStart(t *testing.T) {
	fixture := hostfixture.New(t)
	guard := hostfixture.Guard(func(_ context.Context, _ string, callback func() error) error { return callback() })
	_, waits := hostfixture.Inert()
	_, observation, err := hostoptions.Prepare(fixture.Origin, fixture.Artifacts, fixture.Selected, guard, waits, hostfixture.Callbacks())
	if err != nil {
		t.Fatal(err)
	}
	denied := errors.New("purpose validation refused")
	starts := 0
	purpose := runtimeRestartStartGuard{guard: observation, check: func(context.Context, string) error { return denied }}
	start := func() error { starts++; return nil }
	if err = purpose.GuardDaemonStart(t.Context(), fixture.Origin.Root(), start); !errors.Is(err, denied) || starts != 0 || observation.Disposition() != (infradisposition.Disposition{}) {
		t.Fatalf("validation/no-op fabricated Start: starts=%d outcome=%+v err=%v", starts, observation.Disposition(), err)
	}
	purpose.check = func(context.Context, string) error { return nil }
	if err = purpose.GuardDaemonStart(t.Context(), fixture.Origin.Root(), start); err != nil || starts != 1 || observation.Disposition().Kind != infradisposition.DispositionStarted {
		t.Fatalf("real successful callback lost its one Start: starts=%d outcome=%+v err=%v", starts, observation.Disposition(), err)
	}
}

type runtimeCustodyAliasError struct{}

func (runtimeCustodyAliasError) Error() string { return "fixture custody alias" }
func (runtimeCustodyAliasError) Is(target error) bool {
	return target == waitcustody.ErrDaemonWaitCustody
}

func TestRuntimeRestartCustodyPreservesAmbiguousAndRetainedFailures(t *testing.T) {
	missing := waitcustody.ErrDaemonWaitCustody
	mixed := errors.Join(missing, errors.New("fixture immutable birth observation failed"))
	retainedStore := &infrastructureRoutingCleanupError{resources: &infrastructureRoutingResources{target: &taskdir.Store{}}, cause: missing}
	for _, fixture := range []struct {
		name    string
		err     error
		custody infrarestart.RuntimeRestartCustody
	}{
		{"available", nil, infrarestart.RuntimeRestartCustodyAvailable},
		{"missing exact custody", missing, infrarestart.RuntimeRestartCustodyUnavailable},
		{"mixed missing and birth failure", mixed, infrarestart.RuntimeRestartCustodyUnknown},
		{"wrong root identity", infraorigin.ErrIdentity, infrarestart.RuntimeRestartCustodyUnknown},
		{"sentinel Is alias", runtimeCustodyAliasError{}, infrarestart.RuntimeRestartCustodyUnknown},
		{"retained resident", &retainedfault.Error{Cause: missing}, infrarestart.RuntimeRestartCustodyUnknown},
		{"retained root store", retainedStore, infrarestart.RuntimeRestartCustodyUnknown},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			custody, err := restartcustody.Classify(fixture.err)
			if custody != fixture.custody {
				t.Fatalf("ambiguous failure became a factual custody result: custody=%s err=%v", custody, err)
			}
			if fixture.custody == infrarestart.RuntimeRestartCustodyUnknown && !reflect.ValueOf(err).Equal(reflect.ValueOf(fixture.err)) {
				t.Fatalf("unknown custody lost its full local cause: got=%v want=%v", err, fixture.err)
			}
			if fixture.custody != infrarestart.RuntimeRestartCustodyUnknown && err != nil {
				t.Fatalf("exact factual custody gained a failure: %v", err)
			}
		})
	}
}
