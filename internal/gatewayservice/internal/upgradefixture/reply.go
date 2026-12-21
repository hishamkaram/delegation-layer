package upgradefixture

import (
	"encoding/json"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
)

func Request(profile, executable string) guiupgrade.Request {
	root := filepath.Dir(profile)
	return guiupgrade.Request{Profile: profile, Root: root, ExpectedRoot: "opaque-original-root", Executable: executable, Accepted: true, SavedSource: guiupgrade.Source{Executable: executable, Root: root, Context: "opaque-original-root"}}
}

func Reply(request guiupgrade.Request, code int, operation, phase string, pending bool) guiupgrade.Result {
	progress := &guiupgrade.Progress{Phase: "complete"}
	if pending {
		progress.Phase = "supervisor_transition"
	}
	progress.Native.RootContextMatches, progress.Native.CapabilitiesVerified = !pending, !pending
	progress.Supervisor.OperationID, progress.Supervisor.Phase, progress.Supervisor.Pending = operation, phase, pending
	reply := guiupgrade.PublicResult{SchemaVersion: 1, Command: "gateway", Action: "upgrade", Profile: request.Profile, Upgrade: progress}
	if code != 0 {
		reply.Failure = "gateway_upgrade_pending"
	}
	payload, err := json.Marshal(reply)
	if err != nil {
		return guiupgrade.Result{}
	}
	return guiupgrade.Result{Version: 1, Invocation: request.Invocation, ExitCode: code, Response: payload, OperationID: operation, Phase: phase, Pending: pending}
}

func MaintenancePending(request guiupgrade.Request) (guiupgrade.Result, error) {
	result := Reply(request, 3, "", "", false)
	value, err := result.PublicUpgrade()
	if err != nil {
		return result, err
	}
	value.Upgrade.Phase = "supervisor_maintenance_pending"
	value.Upgrade.Native.RootContextMatches, value.Upgrade.Native.CapabilitiesVerified = false, false
	result.Response, err = json.Marshal(value)
	return result, err
}

func VerificationFailure(request guiupgrade.Request, phase string, handoff bool) (guiupgrade.Result, error) {
	result := Reply(request, 1, "", "", false)
	value, err := result.PublicUpgrade()
	if err != nil {
		return result, err
	}
	value.Upgrade.Phase = phase
	value.Upgrade.Native.RootContextMatches, value.Upgrade.Native.CapabilitiesVerified = false, false
	value.Upgrade.Supervisor.HandoffNeeded = handoff
	result.Response, err = json.Marshal(value)
	return result, err
}
