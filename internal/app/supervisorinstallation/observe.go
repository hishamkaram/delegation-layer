package supervisorinstallation

import (
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	installedbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/binding"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"

	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func Observe(root string, lookup func() installation.ExecutableLookup, response controlresponse.Envelope, code int) {
	control := response.SupervisorControl
	if control == nil {
		return
	}
	binding, found, err := bindingrecord.Read(root)
	var recorded *supervisorref.SupervisorRef
	if found && err == nil {
		recorded = &binding
	}
	observation := installedbinding.ObserveSupervisorBinding(installedbinding.BindingRuntimeSelected, installation.ObserveSelectedSupervisorPair(lookup()), recorded, err)
	control.InstallationBinding = &observation
	if code == 0 && control.FirstBlocker == nil && control.NextAction == "none" && observation.HandoffAdvised() {
		control.NextAction = "run_supervisor_ensure_owner"
	}
}
