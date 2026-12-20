package capability

import (
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
)

// ProviderDescriptionReader supplies the catalog declaration at the workflow's
// capability-observation boundary. The returned description is detached data.
type ProviderDescriptionReader func(string) (providercontract.Description, error)

type CapabilityEvidence struct {
	Description providercontract.Description
	Runtime     *RuntimeCapabilityEvidence
}

type RuntimeCapabilityEvidence struct {
	Version          string
	ExecutableSHA256 string
	HelpArgs         []string
	RequiredFlags    []string
}
