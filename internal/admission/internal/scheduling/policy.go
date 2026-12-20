package scheduling

import (
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
)

func Concurrent(root string, binding inspectioncontract.Binding) bool {
	return binding.DefinitionRevision == providercontract.RuntimeInspectionRevision && binding.CapabilitySHA256 != "" && supervisorroot.IsPrivateConfig(root, binding.Supervisor.ConfigPath)
}
