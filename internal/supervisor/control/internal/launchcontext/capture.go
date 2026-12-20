package launchcontext

import (
	"runtime"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeenv"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	pueueenv "github.com/hishamkaram/delegation-layer/internal/pueue/controlenv"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Capture snapshots the effective options already
// selected by trusted supervisor composition, after its existing provider merge.
// It adds no environment-selection policy. RPC data cannot call this producer
// or become executable/source authority through the resulting record.
func Capture(pin taskdir.RootPin, options pueue.Options, selectedClient string) (infralaunch.LaunchContext, error) {
	control := options.Environment
	if control == nil {
		control = pueueenv.Default()
	}
	maintenance := options.PrivateMaintenanceEnvironment
	if maintenance == nil {
		maintenance = pueueenv.Default()
	}
	// Incoming evidence must be extracted by composition before this overlay;
	// removal and rebasing do not authorize an outside owner.
	origin, err := infraorigin.NewOrigin(pin.Root(), pin.RootID())
	if err != nil {
		return infralaunch.LaunchContext{}, err
	}
	control, err = infraorigin.WithOrigin(scopeenv.WithoutMarker(control), origin)
	if err != nil {
		return infralaunch.LaunchContext{}, err
	}
	maintenance, err = infraorigin.WithOrigin(scopeenv.WithoutMarker(maintenance), origin)
	if err != nil {
		return infralaunch.LaunchContext{}, err
	}
	record := infralaunch.LaunchContext{
		Protocol: infraprotocol.RecordProtocolVersion, Root: pin.Root(), RootID: pin.RootID(), OS: runtime.GOOS, SupervisorExecutable: selectedClient,
		ControlEnvironment: control, MaintenanceEnvironment: maintenance,
	}
	if _, err = record.Digest(); err != nil {
		return infralaunch.LaunchContext{}, err
	}
	return record, nil
}
