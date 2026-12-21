package probe

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/maintenanceport"
	"github.com/hishamkaram/delegation-layer/internal/predicate"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/rootcontext"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/testcontext"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	installedbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/binding"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/connectorfeature"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/connectorfacts"
	"github.com/hishamkaram/delegation-layer/internal/workspacefiles"
)

type upgradePublicRunner struct {
	root, rootToken, executable string
	rootID                      string
	statusRootID                *string
	features                    []string
	calls                       [][]string
	scopesFailure               bool
	requestPath                 string
	binding                     installedbinding.BindingObservation
	readiness                   *nativeSupervisorControl
}

func (r *upgradePublicRunner) Run(ctx context.Context, executable string, args []string) (gatewayservice.Result, error) {
	if err := ctx.Err(); err != nil {
		return gatewayservice.Result{}, err
	}
	if executable != r.executable {
		return gatewayservice.Result{}, taskfault.ErrIdentityMismatch
	}
	r.calls = append(r.calls, slices.Clone(args))
	value := nativeEnvelope{SchemaVersion: 1, RootID: r.rootID}
	result := gatewayservice.Result{}
	switch args[0] {
	case "context":
		if !slices.Equal(args, []string{"context", "inspect", "--root", r.root, "--json"}) {
			return result, taskfault.ErrIdentityMismatch
		}
		value.Command = "context"
		value.Connector = &connectorfacts.ConnectorContextObservation{ContractVersion: 1, RootToken: r.rootToken, Features: r.features}
	case "providers":
		if !slices.Equal(args, []string{"providers", "--json"}) {
			return result, taskfault.ErrIdentityMismatch
		}
		value.Providers = []providercontract.Description{}
	case "filesystem":
		var err error
		value, result.ExitCode, err = r.filesystem(args)
		if err != nil {
			return result, err
		}
	case "supervisor":
		if !slices.Equal(args, []string{"supervisor", "status", "--root", r.root, "--json"}) {
			return result, taskfault.ErrIdentityMismatch
		}
		value.Command = "supervisor"
		if r.statusRootID != nil {
			value.RootID = *r.statusRootID
		}
		value.SupervisorControl = &nativeSupervisorControl{State: "ready", NextAction: "none", InstallationBinding: &r.binding}
		if r.readiness != nil {
			value.SupervisorControl = r.readiness
		}
	default:
		return result, taskfault.ErrIdentityMismatch
	}
	var err error
	result.Stdout, err = json.Marshal(value)
	return result, err
}

func (r *upgradePublicRunner) filesystem(args []string) (nativeEnvelope, int, error) {
	if len(args) != 7 || !slices.Equal(args[:3], []string{"filesystem", "scopes", "--request"}) || !slices.Equal(args[4:], []string{"--root", r.root, "--json"}) {
		return nativeEnvelope{}, 0, taskfault.ErrIdentityMismatch
	}
	r.requestPath = args[3]
	if err := r.checkRequest(); err != nil {
		return nativeEnvelope{}, 0, err
	}
	value := nativeEnvelope{SchemaVersion: 1, Command: "filesystem"}
	if r.scopesFailure {
		value.Failure = json.RawMessage(`{"code":"unsupported"}`)
		return value, 1, nil
	}
	value.Filesystem = &workspacefiles.Result{SchemaVersion: 1, Operation: workspacefiles.Scopes, ObservedAt: time.Now(), Scopes: &workspacefiles.ScopesResult{Scopes: []workspacefiles.ObservedScope{}}}
	return value, 0, nil
}

func (r *upgradePublicRunner) checkRequest() error {
	info, err := os.Stat(r.requestPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		return errors.Join(taskfault.ErrIdentityMismatch, err)
	}
	data, err := os.ReadFile(r.requestPath)
	if err != nil {
		return err
	}
	var request workspacefiles.Request
	if err = controlrecord.DecodeStrict(data, &request); err != nil || request.ExpectedRoot != r.rootToken || request.Scope != (workspacefiles.Scope{}) {
		return errors.Join(taskfault.ErrIdentityMismatch, err)
	}
	return nil
}

func upgradePublicFixture(t *testing.T) (nativeInstallation, *upgradePublicRunner) {
	t.Helper()
	root, observed, err := rootcontext.Inspect(testcontext.Bounded(t), filepath.Join(t.TempDir(), "state"), predicate.Default(), true)
	if err != nil {
		t.Fatal(err)
	}
	store, err := taskdir.OpenExistingStoreMetadataContext(testcontext.Bounded(t), root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	rootID := store.RootID
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	runner := &upgradePublicRunner{rootID: rootID, root: root, rootToken: observed.RootToken, executable: "/selected/delegate", features: []string{connectorfeature.WorkspaceFilesystemFeature, connectorfeature.NativeExecutionOptionsFeature, connectorfeature.ProjectTokenSHA256Feature, connectorfeature.GuardedContinuationFeature, connectorfeature.ScopedModelDiscoveryFeature}, binding: installedbinding.BindingObservation{Relation: installedbinding.BindingCurrent, Client: installedbinding.RoleBindingObservation{SelectedAvailability: installedbinding.AvailabilityPresent}, Daemon: installedbinding.RoleBindingObservation{SelectedAvailability: installedbinding.AvailabilityPresent}}}
	return nativeInstallation{executable: runner.executable, runner: runner, registry: predicate.Default()}, runner
}

func TestGatewayUpgradePublicPreflightRequiresFeaturesAndFunctionalScopes(t *testing.T) {
	for _, missing := range []string{"none", connectorfeature.WorkspaceFilesystemFeature, connectorfeature.NativeExecutionOptionsFeature, connectorfeature.ProjectTokenSHA256Feature, connectorfeature.GuardedContinuationFeature, connectorfeature.ScopedModelDiscoveryFeature, "functional scopes"} {
		t.Run(missing, func(t *testing.T) { checkUpgradePublicPreflight(t, missing) })
	}
}

func checkUpgradePublicPreflight(t *testing.T, missing string) {
	t.Helper()
	native, runner := upgradePublicFixture(t)
	if missing == "functional scopes" {
		runner.scopesFailure = true
	} else {
		runner.features = slices.DeleteFunc(runner.features, func(value string) bool { return value == missing })
	}
	err := native.Verify(testcontext.Bounded(t), runner.root, runner.rootToken)
	if missing == "none" {
		if err != nil || len(runner.calls) != 3 {
			t.Fatalf("compatible public preflight failed: calls=%v err=%v", runner.calls, err)
		}
	} else if !errors.Is(err, nativeupgrade.ErrInstallationMigrationRequired) {
		t.Fatalf("missing %s was accepted: %v", missing, err)
	}
	if runner.requestPath != "" {
		if _, statErr := os.Lstat(runner.requestPath); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("owned preflight request was retained: %v", statErr)
		}
	}
}

func TestGatewayUpgradeReadySupervisorNeedsNoNewOperation(t *testing.T) {
	native, runner := upgradePublicFixture(t)
	maintenance := &maintenanceport.Reply{}
	native.maintenance = maintenance
	transition, err := native.Inspect(testcontext.Bounded(t), runner.root, runner.rootToken)
	if err != nil || transition.Pending || transition.HandoffNeeded {
		t.Fatalf("ready supervisor requested handoff: %+v %v", transition, err)
	}
	after, err := native.Ensure(testcontext.Bounded(t), runner.root, runner.rootToken, transition)
	if err != nil || after != transition || len(runner.calls) != 0 || maintenance.Request != (nativeupgrade.NativeMaintenanceRequest{Root: runner.root, ExpectedRoot: runner.rootToken}) {
		t.Fatalf("ready supervisor caused mutation: %+v %v", runner.calls, err)
	}
}

func TestGatewayUpgradeInspectUsesOnlyJournalAuthority(t *testing.T) {
	native, runner := upgradePublicFixture(t)
	runner.binding.Relation = installedbinding.BindingDifferent
	transition, err := native.Inspect(testcontext.Bounded(t), runner.root, runner.rootToken)
	if err != nil || transition != (nativeupgrade.NativeTransition{}) || len(runner.calls) != 0 {
		t.Fatalf("passive status became maintenance authority: %+v %v", transition, err)
	}
	// A different connector executable alone is not this source observation.
	runner.binding.Relation = installedbinding.BindingCurrent
	runner.executable = "/other/selected/delegate"
	native.executable = runner.executable
	transition, err = native.Inspect(testcontext.Bounded(t), runner.root, runner.rootToken)
	if err != nil || transition.HandoffNeeded {
		t.Fatalf("connector pathname invented supervisor drift: %+v %v", transition, err)
	}
}

func TestGatewayUpgradeNativeGuardRejectsDifferentOriginalRoot(t *testing.T) {
	native, runner := upgradePublicFixture(t)
	_, err := native.Inspect(testcontext.Bounded(t), runner.root, strings.Repeat("0", 64))
	if !errors.Is(err, taskfault.ErrIdentityMismatch) || len(runner.calls) != 0 {
		t.Fatalf("different root reached public supervisor control: calls=%v err=%v", runner.calls, err)
	}
	if err = native.Verify(testcontext.Bounded(t), runner.root, strings.Repeat("0", 64)); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("public context root mismatch became installation advice: %v", err)
	}
}

func TestGatewayUpgradeUninitializedSupervisorStillRequiresInstalledPair(t *testing.T) {
	native, runner := upgradePublicFixture(t)
	runner.binding.Relation = installedbinding.BindingNotInitialized
	runner.binding.Daemon.SelectedAvailability = installedbinding.AvailabilityMissing
	err := native.VerifyReady(testcontext.Bounded(t), runner.root, runner.rootToken)
	if !errors.Is(err, nativeupgrade.ErrInstallationMigrationRequired) {
		t.Fatalf("missing selected pair was declared compatible: %v", err)
	}
}

func TestGatewayUpgradeMaintenanceUsesAppPortAndPreservesFaults(t *testing.T) {
	fault := errors.New("native storage fault")
	for _, test := range []struct {
		name    string
		cause   error
		pending bool
	}{
		{"ready without operation", nil, false},
		{"busy without operation", nativeupgrade.ErrNativeUpgradePending, true},
		{"hard fault", fault, false},
		{"pending cancellation", errors.Join(nativeupgrade.ErrNativeUpgradePending, context.Canceled), false},
		{"pending deadline", errors.Join(nativeupgrade.ErrNativeUpgradePending, context.DeadlineExceeded), false},
		{"pending hard fault", errors.Join(nativeupgrade.ErrNativeUpgradePending, fault), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			native, runner := upgradePublicFixture(t)
			maintenance := &maintenanceport.Reply{Cause: test.cause}
			native.maintenance = maintenance
			observed, err := native.Ensure(testcontext.Bounded(t), runner.root, runner.rootToken, nativeupgrade.NativeTransition{HandoffNeeded: true})
			if observed != (nativeupgrade.NativeTransition{}) || !errors.Is(err, test.cause) {
				t.Fatalf("Native's zero-operation observation or error changed: observed=%+v err=%v", observed, err)
			}
			want := nativeupgrade.NativeMaintenanceRequest{Root: runner.root, ExpectedRoot: runner.rootToken}
			if maintenance.Request != want || len(runner.calls) != 0 {
				t.Fatalf("maintenance escaped App's port: request=%+v commands=%v", maintenance.Request, runner.calls)
			}
			if errors.Is(err, nativeupgrade.ErrInstallationMigrationRequired) {
				t.Fatal("Native control fault became installation incompatibility")
			}
			if nativeupgrade.PendingOnly(err) != test.pending {
				t.Fatalf("mixed fault became clean Native pending: %v", err)
			}
		})
	}
}

func TestGatewayUpgradeMaintenanceAttributesOnlyExactObservedOperation(t *testing.T) {
	operation := "upgrade-v1:" + strings.Repeat("a", 32)
	other := "upgrade-v1:" + strings.Repeat("b", 32)
	fault := errors.New("native publication fault")
	for _, test := range []struct {
		name     string
		observed nativeupgrade.NativeTransition
		want     error
	}{
		{"known operation absent", nativeupgrade.NativeTransition{}, task.ErrEvidenceFault},
		{"returned operation absent", nativeupgrade.NativeTransition{OperationID: operation, Phase: "migrating"}, task.ErrEvidenceFault},
		{"different operation", nativeupgrade.NativeTransition{OperationID: other, Phase: "migrating"}, task.ErrRequestConflict},
		{"invalid operation", nativeupgrade.NativeTransition{OperationID: "invalid"}, upgradestate.ErrPrivateUpgradeOperation},
	} {
		t.Run(test.name, func(t *testing.T) {
			native, runner := upgradePublicFixture(t)
			maintenance := &maintenanceport.Reply{Observed: test.observed, Cause: fault}
			native.maintenance = maintenance
			observed, err := native.Ensure(testcontext.Bounded(t), runner.root, runner.rootToken, nativeupgrade.NativeTransition{OperationID: operation, Phase: "draining", Pending: true})
			if !errors.Is(err, test.want) || !errors.Is(err, fault) || observed != test.observed {
				t.Fatalf("exact operation/error attribution changed: observed=%+v err=%v", observed, err)
			}
			if maintenance.Request.OperationID != operation || len(runner.calls) != 0 {
				t.Fatal("exact operation was replaced by unbound or subprocess maintenance")
			}
		})
	}
}

func TestGatewayUpgradeMaintenanceRequiresExplicitAuthority(t *testing.T) {
	native, runner := upgradePublicFixture(t)
	_, err := native.Ensure(testcontext.Bounded(t), runner.root, runner.rootToken, nativeupgrade.NativeTransition{HandoffNeeded: true})
	if err == nil || errors.Is(err, nativeupgrade.ErrInstallationMigrationRequired) || len(runner.calls) != 0 {
		t.Fatalf("missing App authority fell back to subprocess or migration advice: calls=%v err=%v", runner.calls, err)
	}
}
