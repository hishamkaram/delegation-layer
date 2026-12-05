package supervisor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type diagnosticUpgradeRouting struct {
	controlRoutingFunc
	calls int
}

func (r *diagnosticUpgradeRouting) UpgradeOwn(context.Context, *taskdir.Store, infrastructure.LaunchContext, infrastructure.UpgradeRequest, bool) (infrastructure.UpgradeOutcome, error) {
	r.calls++
	return infrastructure.UpgradeOutcome{}, errors.New("unexpected upgrade routing")
}

func TestUpgradeClientPreparationDiagnostics(t *testing.T) {
	for _, name := range []string{"installation_selection", "context_capture", "routing_validation", "records"} {
		t.Run(name, func(t *testing.T) {
			store := newGenerationStore(t)
			routing := &diagnosticUpgradeRouting{}
			runtime, ctx, wantCause := upgradePreparationDiagnosticCase(t, name, routing)
			outcome, err := runtime.UpgradeOwn(ctx, store, infrastructure.UpgradeRequest{Action: infrastructure.UpgradeEnsure}, false)
			var failure *infrastructure.UpgradeClientFailureError
			if outcome != (infrastructure.UpgradeOutcome{}) || !errors.Is(err, wantCause) || !errors.As(err, &failure) {
				t.Fatalf("preparation lost original failure: outcome=%+v err=%v", outcome, err)
			}
			if failure.Phase != infrastructure.UpgradeClientPrepare || string(failure.Step) != name || failure.OutcomeUnknown {
				t.Fatalf("incorrect preparation diagnostic: %+v", failure)
			}
			if name == "installation_selection" && (!errors.Is(err, os.ErrNotExist) || failure.CauseCategory() != "operational") {
				t.Fatalf("selected pair loss lost file/configuration cause: missing=%t category=%s err=%v", errors.Is(err, os.ErrNotExist), failure.CauseCategory(), err)
			}
			if routing.calls != 0 {
				t.Fatalf("preparation failure reached mutation routing %d times", routing.calls)
			}
			if _, statErr := os.Lstat(filepath.Join(store.Root, ".supervisor")); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("preparation failure created supervisor state: %v", statErr)
			}
			requireUpgradeDiagnosticRedacted(t, err, store.Root, "secret", runtime.Lookup.InitialExecutable)
		})
	}
}

func upgradePreparationDiagnosticCase(t *testing.T, name string, routing *diagnosticUpgradeRouting) (ControlRuntime, context.Context, error) {
	t.Helper()
	runtime := ControlRuntime{Routing: routing}
	ctx := t.Context()
	switch name {
	case "installation_selection":
		runtime.Lookup = installation.ExecutableLookup{InitialExecutable: filepath.Join(t.TempDir(), "pueue")}
		return runtime, ctx, pueue.ErrConfiguration
	case "context_capture":
		runtime.Lookup = controlRoutingLookup(t)
		runtime.Options = pueue.Options{Environment: []string{"PRIVATE=secret\x00value"}, PrivateMaintenanceEnvironment: []string{}}
		return runtime, ctx, infrastructure.ErrIdentity
	case "routing_validation":
		runtime.Routing = controlRoutingFunc(nil)
		return runtime, ctx, ErrInfrastructureAuthorityUnavailable
	case "records":
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		return runtime, canceled, context.Canceled
	default:
		t.Fatalf("unknown diagnostic case %q", name)
		return runtime, ctx, nil
	}
}

func requireUpgradeDiagnosticRedacted(t *testing.T, err error, privateValues ...string) {
	t.Helper()
	for _, private := range privateValues {
		if private != "" && strings.Contains(err.Error(), private) {
			t.Fatalf("preparation error exposed private input: %v", err)
		}
	}
}
