package installedpath

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// BindClient validates installed client metadata without reading executable bytes.
func BindClient(binding supervisorref.SupervisorRef) (supervisorref.SupervisorRef, error) {
	executable, err := Canonical(binding.ClientExecutable)
	if err != nil || executable != binding.ClientExecutable {
		return supervisorref.SupervisorRef{}, prooferr.Classify(protocol.ErrBinding, err)
	}
	return RuntimeBinding(binding, ""), nil
}

// RuntimeBinding derives the in-place transport identity without touching disk.
func RuntimeBinding(binding supervisorref.SupervisorRef, runtimeClient string) supervisorref.SupervisorRef {
	binding.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	binding.ClientSHA256, binding.DaemonSHA256 = "", ""
	if runtimeClient != "" {
		binding.ClientExecutable = runtimeClient
	}
	return binding
}
