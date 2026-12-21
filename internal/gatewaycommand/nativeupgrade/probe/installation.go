package probe

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade"
	"github.com/hishamkaram/delegation-layer/internal/predicate"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice"
	gatewayrunner "github.com/hishamkaram/delegation-layer/internal/gatewayservice/runner"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	installedbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/binding"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/connectorfeature"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/connectorfacts"
	"github.com/hishamkaram/delegation-layer/internal/workspacefiles"
)

type nativeCommandRunner interface {
	Run(context.Context, string, []string) (gatewayservice.Result, error)
}

type nativeInstallation struct {
	executable        string
	runner            nativeCommandRunner
	registry          predicate.Registry
	maintenance       nativeupgrade.NativeMaintenance
	expectedOperation string
}

func Open(executable string, environment []string, registry predicate.Registry, maintenance nativeupgrade.NativeMaintenance, expectedOperation string) (nativeupgrade.NativeInstallation, error) {
	runner, err := gatewayrunner.NewNativeRunner(executable, environment)
	if err != nil {
		return nil, err
	}
	return nativeInstallation{executable: executable, runner: runner, registry: registry, maintenance: maintenance, expectedOperation: expectedOperation}, nil
}

// This is a consumer-owned projection of additive Native JSON. Only fields
// needed for the stated proof are decoded; every used field is checked below.
type nativeEnvelope struct {
	SchemaVersion     int                                         `json:"schema_version"`
	Command           string                                      `json:"command"`
	RootID            string                                      `json:"root_id"`
	Error             string                                      `json:"error"`
	Failure           json.RawMessage                             `json:"failure"`
	Connector         *connectorfacts.ConnectorContextObservation `json:"connector"`
	Providers         []providercontract.Description              `json:"providers"`
	Filesystem        *workspacefiles.Result                      `json:"filesystem"`
	SupervisorControl *nativeSupervisorControl                    `json:"supervisor_control"`
}

type nativeSupervisorControl struct {
	State               string                               `json:"state"`
	NextAction          string                               `json:"next_action"`
	InstallationBinding *installedbinding.BindingObservation `json:"installation_binding"`
}

func (n nativeInstallation) command(ctx context.Context, args ...string) (nativeEnvelope, int, error) {
	result, err := n.runner.Run(ctx, n.executable, args)
	if err != nil {
		return nativeEnvelope{}, result.ExitCode, err
	}
	var envelope nativeEnvelope
	if err = json.Unmarshal(result.Stdout, &envelope); err != nil || envelope.SchemaVersion != 1 {
		return nativeEnvelope{}, result.ExitCode, errors.Join(nativeupgrade.ErrInstallationMigrationRequired, err)
	}
	return envelope, result.ExitCode, nil
}

func nativeCommandSucceeded(envelope nativeEnvelope, exit int, command string) bool {
	return exit == 0 && envelope.Command == command && envelope.Error == "" && (len(envelope.Failure) == 0 || string(envelope.Failure) == "null")
}

func (n nativeInstallation) Verify(ctx context.Context, root, expectedRoot string) error {
	_, err := n.verifyCapabilities(ctx, root, expectedRoot)
	return err
}

func (n nativeInstallation) verifyCapabilities(ctx context.Context, root, expectedRoot string) (string, error) {
	observed, exit, err := n.command(ctx, "context", "inspect", "--root", root, "--json")
	if err != nil {
		return "", err
	}
	if !nativeCommandSucceeded(observed, exit, "context") || observed.Connector == nil || observed.Connector.ContractVersion != 1 {
		return "", nativeupgrade.ErrInstallationMigrationRequired
	}
	if recordid.ValidateRootID(observed.RootID) != nil {
		return "", taskfault.ErrIdentityMismatch
	}
	if observed.Connector.RootToken != expectedRoot {
		return "", taskfault.ErrIdentityMismatch
	}
	for _, feature := range []string{connectorfeature.WorkspaceFilesystemFeature, connectorfeature.NativeExecutionOptionsFeature, connectorfeature.ProjectTokenSHA256Feature, connectorfeature.GuardedContinuationFeature, connectorfeature.ScopedModelDiscoveryFeature} {
		if !slices.Contains(observed.Connector.Features, feature) {
			return "", nativeupgrade.ErrInstallationMigrationRequired
		}
	}
	providers, exit, err := n.command(ctx, "providers", "--json")
	if err != nil {
		return "", err
	}
	if !nativeCommandSucceeded(providers, exit, "") || providers.Providers == nil {
		// providers has no command field in its public response.
		return "", nativeupgrade.ErrInstallationMigrationRequired
	}
	if err = n.verifyScopes(ctx, root, expectedRoot); err != nil {
		return "", err
	}
	return observed.RootID, nil
}

// VerifyReady is the final passive admission check, after Native has had its
// opportunity to finish the derived edge. Initial capability verification must
// not refuse the repairable state before that owner call.
func (n nativeInstallation) VerifyReady(ctx context.Context, root, expectedRoot string) error {
	rootID, err := n.verifyCapabilities(ctx, root, expectedRoot)
	if err != nil {
		return err
	}
	status, exit, err := n.command(ctx, "supervisor", "status", "--root", root, "--json")
	if err != nil {
		return err
	}
	if status.RootID != rootID {
		return taskfault.ErrIdentityMismatch
	}
	if !nativeCommandSucceeded(status, exit, "supervisor") || !nativeAdmissionReady(status.SupervisorControl) {
		return nativeupgrade.ErrInstallationMigrationRequired
	}
	return nil
}

func nativeAdmissionReady(control *nativeSupervisorControl) bool {
	if control == nil || !nativeSupervisorPairCurrent(control.InstallationBinding) || control.NextAction != "none" {
		return false
	}
	switch control.State {
	case "ready", "migrated", "not_initialized":
		return true
	default:
		return false
	}
}

func (n nativeInstallation) verifyScopes(ctx context.Context, root, expectedRoot string) (resultErr error) {
	directory, err := filepath.Abs(os.TempDir())
	if err != nil {
		return err
	}
	parent, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, parent.Close()) }()
	name := "delegate-gateway-upgrade-scopes-" + rand.Text() + ".json"
	file, err := parent.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	identity, err := file.Stat()
	if err != nil {
		return errors.Join(err, file.Close())
	}
	defer func() {
		current, statErr := parent.Lstat(name)
		var removeErr error = taskfault.ErrIdentityMismatch
		if statErr == nil && os.SameFile(identity, current) {
			removeErr = parent.Remove(name)
		}
		resultErr = errors.Join(resultErr, file.Close(), statErr, removeErr)
	}()
	request := workspacefiles.Request{ExpectedRoot: expectedRoot}
	if err = json.NewEncoder(file).Encode(request); err != nil {
		return err
	}
	if err = file.Sync(); err != nil {
		return err
	}
	observed, exit, err := n.command(ctx, "filesystem", "scopes", "--request", filepath.Join(directory, name), "--root", root, "--json")
	if err != nil {
		return err
	}
	if !nativeScopesObserved(observed, exit) {
		return nativeupgrade.ErrInstallationMigrationRequired
	}
	return nil
}

func nativeScopesObserved(observed nativeEnvelope, exit int) bool {
	result := observed.Filesystem
	return nativeCommandSucceeded(observed, exit, "filesystem") && result != nil && result.SchemaVersion == workspacefiles.SchemaVersion && result.Operation == workspacefiles.Scopes && result.Scopes != nil && !result.ObservedAt.IsZero()
}

func (n nativeInstallation) inspectJournal(ctx context.Context, root, expectedRoot, operation string) (transition nativeupgrade.NativeTransition, resultErr error) {
	store, err := taskdir.OpenExistingStoreMetadataContext(ctx, root, n.registry)
	if err != nil {
		return transition, err
	}
	defer func() { resultErr = errors.Join(resultErr, store.Close()) }()
	rootToken, err := store.RootTokenContext(ctx)
	if err != nil || rootToken != expectedRoot {
		return transition, prooferr.Classify(taskfault.ErrIdentityMismatch, err)
	}
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		return transition, err
	}
	op := upgradestate.UpgradeOperationID("")
	if operation != "" {
		op, err = upgradestate.ParseUpgradeOperationID(operation)
		if err != nil {
			return transition, err
		}
	}
	observed, found, err := upgradeview.Observe(ctx, pin, op)
	if err != nil || !found {
		return transition, err
	}
	return nativeupgrade.NativeTransition{OperationID: string(observed.OperationID), Phase: string(observed.Phase), Pending: !observed.Completed}, nil
}

// Inspect reads only canonical root/journal facts. Dated status is final
// verification, never a pre-owner decision that could block runtime recovery.
func (n nativeInstallation) Inspect(ctx context.Context, root, expectedRoot string) (nativeupgrade.NativeTransition, error) {
	if n.expectedOperation != "" {
		return n.inspectExpectedOperation(ctx, root, expectedRoot)
	}
	return n.inspectJournal(ctx, root, expectedRoot, "")
}

func (n nativeInstallation) inspectExpectedOperation(ctx context.Context, root, expectedRoot string) (nativeupgrade.NativeTransition, error) {
	exact, err := n.inspectJournal(ctx, root, expectedRoot, n.expectedOperation)
	if err != nil {
		return exact, err
	}
	if exact.OperationID != n.expectedOperation {
		return exact, task.ErrEvidenceFault
	}
	if !exact.Pending {
		return exact, nil
	}
	current, err := n.inspectJournal(ctx, root, expectedRoot, "")
	if err == nil && current.OperationID != exact.OperationID {
		err = task.ErrRequestConflict
	}
	return exact, err
}

func nativeSupervisorPairCurrent(binding *installedbinding.BindingObservation) bool {
	return binding != nil && binding.Client.SelectedAvailability == installedbinding.AvailabilityPresent && binding.Daemon.SelectedAvailability == installedbinding.AvailabilityPresent && (binding.Relation == installedbinding.BindingCurrent || binding.Relation == installedbinding.BindingNotInitialized)
}

func (n nativeInstallation) Ensure(ctx context.Context, root, expectedRoot string, previous nativeupgrade.NativeTransition) (nativeupgrade.NativeTransition, error) {
	if err := previous.Validate(); err != nil {
		return previous, err
	}
	if n.maintenance == nil {
		return previous, errors.New("native maintenance authority is unavailable")
	}
	if previous.OperationID != "" && !previous.Pending {
		return n.ensureCurrentAdmission(ctx, root, expectedRoot, previous)
	}
	request := nativeupgrade.NativeMaintenanceRequest{Root: root, ExpectedRoot: expectedRoot, OperationID: previous.OperationID}
	observed, controlErr := n.maintenance.Ensure(ctx, request)
	current, err := n.settleMaintenance(ctx, request, observed, controlErr)
	if current.OperationID != "" && !current.Pending && (err == nil || nativeupgrade.PendingOnly(err)) {
		return n.ensureCurrentAdmission(ctx, root, expectedRoot, current)
	}
	if err == nil && current == (nativeupgrade.NativeTransition{}) {
		latest, readErr := n.inspectJournal(ctx, root, expectedRoot, "")
		if readErr != nil {
			return current, readErr
		}
		if latest.OperationID != "" {
			return current, task.ErrRequestConflict
		}
	}
	return current, err
}

func (n nativeInstallation) ensureCurrentAdmission(ctx context.Context, root, expectedRoot string, previous nativeupgrade.NativeTransition) (nativeupgrade.NativeTransition, error) {
	request := nativeupgrade.NativeMaintenanceRequest{Intent: nativeupgrade.NativeMaintenanceReadyCurrent, Root: root, ExpectedRoot: expectedRoot, OperationID: previous.OperationID}
	observed, err := n.maintenance.Ensure(ctx, request)
	return n.settleMaintenance(ctx, request, observed, err)
}

func (n nativeInstallation) settleMaintenance(ctx context.Context, request nativeupgrade.NativeMaintenanceRequest, observed nativeupgrade.NativeTransition, controlErr error) (nativeupgrade.NativeTransition, error) {
	if err := observed.Validate(); err != nil {
		return observed, errors.Join(controlErr, err)
	}
	operation := observed.OperationID
	if operation == "" {
		operation = request.OperationID
	}
	if request.OperationID != "" && operation != request.OperationID {
		return observed, prooferr.Classify(task.ErrRequestConflict, controlErr)
	}
	if operation == "" {
		// Native may be busy before accepting an operation. Do not attribute
		// that observation to whichever operation a later latest-read finds.
		return observed, controlErr
	}
	current, readErr := n.inspectJournal(ctx, request.Root, request.ExpectedRoot, operation)
	if readErr != nil {
		return observed, errors.Join(controlErr, readErr)
	}
	if current.OperationID != operation {
		return observed, prooferr.Classify(task.ErrEvidenceFault, controlErr)
	}
	if controlErr == nil && current.Pending {
		controlErr = nativeupgrade.ErrNativeUpgradePending
	}
	return current, controlErr
}
