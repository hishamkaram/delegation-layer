package contract

import (
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
)

// RuntimeRequirements covers the arguments used by every CCR launch. The
// route-preserving continuation flag is selected from the supervised launch
// help projection: older CCR releases retain the explicit model/auth route.
func RuntimeRequirements() providercontract.RuntimeCapability {
	return providercontract.RuntimeCapability{VersionArgs: []string{"version"}, HelpArgs: []string{"launch"}, RequiredFlags: []string{"--model", "--auth-mode", "--print", "--permission-mode"}}
}
