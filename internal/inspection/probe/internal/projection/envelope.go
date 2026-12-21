package projection

import (
	"encoding/json"

	"github.com/hishamkaram/delegation-layer/internal/inspection/probe/internal/probefault"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
)

func Encode(definition providerinspection.InspectionDefinition, runtimeFacts *providerfacts.RuntimeFacts, nativeFacts json.RawMessage) (json.RawMessage, error) {
	if runtimeFacts == nil {
		return nativeFacts, nil
	}
	capabilitySHA, err := providerinspection.RuntimeCapabilityDigest(definition)
	if err != nil {
		return nil, probefault.ErrNative
	}
	runtimeFacts.CapabilitySHA256 = capabilitySHA
	return providerfacts.EncodeInspectionFacts(*runtimeFacts, nativeFacts)
}
