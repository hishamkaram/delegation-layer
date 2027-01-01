package failure

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/guifailure"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reconcilefailure"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/servicectl"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/rootcontext"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// NotConnected is the failure of a command that needs a saved Gateway
// connection on a device where nobody made one.
const NotConnected = "gateway_not_connected"

func Project(err error) (failure, next string, exitCode int) {
	if contextFailure, contextNext, contextCode, matched := reconcilefailure.Public(err); matched {
		return contextFailure, contextNext, contextCode
	}
	if guiFailure, guiNext, code, matched := guifailure.Project(err); matched {
		return guiFailure, guiNext, code
	}
	if upgradeFailure, upgradeNext, code, matched := nativeupgrade.PublicError(err); matched {
		return upgradeFailure, upgradeNext, code
	}
	serviceFailure, serviceNext, serviceCode, serviceMatched := servicectl.PublicError(err)
	switch {
	case errors.Is(err, rootcontext.ErrDevicePathActivationRequired):
		return "device_path_activation_required", "run_explicit_device_path_root_cutover", 1
	case errors.Is(err, rootcontext.ErrOfflineCutoverRequired):
		return "root_cutover_required", "run_explicit_offline_cutover", 1
	case errors.Is(err, rootcontext.ErrRootExists):
		return "root_exists", "inspect_existing_root", 1
	case profileAbsent(err):
		return NotConnected, "connect_gateway", 1
	case deviceclient.IsBusy(err):
		return "gateway_profile_in_use", "inspect_same_profile", 3
	case errors.Is(err, deviceclient.ErrTrustChanged):
		return "gateway_trust_changed", "stop_and_report", 1
	case prooferr.DecisionIs(err, deviceclient.ErrConflict):
		return "gateway_connection_conflict", "inspect_same_profile", 1
	case prooferr.ContextInterruptionOnly(err):
		return "gateway_operation_interrupted", "inspect_same_profile", 1
	case prooferr.DecisionIs(err, taskfault.ErrIdentityMismatch):
		return "native_context_changed", "stop_and_report", 1
	case prooferr.DecisionIs(err, task.ErrRequestConflict):
		return "gateway_source_conflict", "inspect_same_profile", 1
	case serviceMatched:
		return serviceFailure, serviceNext, serviceCode
	default:
		failure, next = publicSDKError(err)
		return failure, next, 1
	}
}

// profileAbsent reports a missing profile. IsProfileAbsent alone also accepts
// any other missing file, such as a state root.
func profileAbsent(err error) bool {
	return deviceclient.IsProfileAbsent(err) && errors.Is(err, deviceclient.ErrProfile)
}

func publicSDKError(err error) (code, next string) {
	if errors.Is(err, deviceclient.ErrReplacementRequired) {
		return deviceclient.ErrReplacementRequired.Error(), "authorize_same_profile_replacement"
	}
	for _, kind := range []error{deviceclient.ErrConfiguration, deviceclient.ErrProfile, deviceclient.ErrCapacity, deviceclient.ErrPersistence, deviceclient.ErrDiscovery, deviceclient.ErrUnsupported, deviceclient.ErrTransport, deviceclient.ErrDenied, deviceclient.ErrEnrollment, deviceclient.ErrRevocation} {
		if errors.Is(err, kind) {
			return kind.Error(), "inspect_same_profile"
		}
	}
	return "gateway_operation_failed", "inspect_same_profile"
}
