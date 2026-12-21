package systemd

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/managerstate"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/servicefault"

	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
)

const fields = "LoadState,ActiveState,FragmentPath,DropInPaths,MainPID,ControlPID,NeedDaemonReload,Type,ExitType,Delegate,KillMode,SendSIGKILL,TimeoutStopUSec,Restart"

const PropertyArgument = "--property=" + fields

func Observe(properties map[string]string, installed bool, name, unitPath string) (managerstate.Status, error) {
	status := managerstate.Status{Name: name, Installed: installed, State: managerstate.StateUnknown}
	if properties["LoadState"] == "not-found" && properties["FragmentPath"] == "" && properties["DropInPaths"] == "" {
		// A fresh reload can preserve failed exit history while clearing the
		// absent definition. Its safety properties then describe defaults.
		if !linuxInactive(properties) || properties["MainPID"] != "0" || properties["ControlPID"] != "0" {
			return status, servicefault.ErrManager
		}
		status.State = managerstate.StateAbsent
		return status, nil
	}
	if !installed && ReloadHint(properties, unitPath) {
		return status, servicefault.ErrManagerCacheStale
	}
	if err := validateUnit(properties, installed, unitPath); err != nil {
		return status, err
	}
	switch properties["ActiveState"] {
	case "inactive", "failed":
		status.State = managerstate.StateInactive
	case "active":
		status.State = managerstate.StateRunning
	case "activating", "deactivating", "reloading", "maintenance":
		status.State = managerstate.StatePending
	default:
		return status, servicefault.ErrManager
	}
	return status, nil
}

func validateUnit(properties map[string]string, installed bool, unitPath string) error {
	if !installed || properties["LoadState"] != "loaded" || properties["FragmentPath"] != unitPath || properties["DropInPaths"] != "" {
		return servicedef.ErrForeignService
	}
	return validateLinuxSafety(properties)
}

func validateLinuxSafety(properties map[string]string) error {
	for name, expected := range map[string]string{"Type": "exec", "ExitType": "main", "Delegate": "yes", "KillMode": "process", "SendSIGKILL": "no", "TimeoutStopUSec": "infinity", "Restart": "no"} {
		if properties[name] != expected {
			return servicedef.ErrForeignService
		}
	}
	return nil
}

func linuxInactive(properties map[string]string) bool {
	return properties["ActiveState"] == "inactive" || properties["ActiveState"] == "failed"
}

func Parse(data []byte) (map[string]string, error) {
	properties := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		key, value, found := strings.Cut(line, "=")
		if !found || key == "" {
			return nil, servicefault.ErrManager
		}
		if _, duplicate := properties[key]; duplicate {
			return nil, servicefault.ErrManager
		}
		properties[key] = value
	}
	for _, key := range strings.Split(fields, ",") {
		if _, found := properties[key]; !found {
			return nil, servicefault.ErrManager
		}
	}
	return properties, nil
}

func ReloadHint(properties map[string]string, unitPath string) bool {
	return properties["LoadState"] == "loaded" && properties["FragmentPath"] == unitPath &&
		properties["DropInPaths"] == "" && linuxInactive(properties) &&
		properties["MainPID"] == "0" && properties["ControlPID"] == "0" &&
		properties["NeedDaemonReload"] == "yes" && validateLinuxSafety(properties) == nil
}
