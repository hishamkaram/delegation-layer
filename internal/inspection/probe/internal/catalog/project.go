package catalog

import (
	"encoding/json"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/probe/internal/probefault"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providermodels "github.com/hishamkaram/delegation-layer/internal/provider/models"
)

func Project(definition *providermodels.ModelDiscoveryDefinition, stdout, stderr, help []byte, success bool) (facts json.RawMessage, err error) {
	defer func() {
		if recover() != nil {
			facts = nil
			err = probefault.ErrNative
		}
	}()
	catalog, projectErr := definition.Project(stdout, stderr, help, success)
	if projectErr != nil || providermodels.ValidateModelCatalog(catalog) != nil {
		catalog = providermodels.ModelCatalog{Status: "failed", ReasonCode: "invalid_native_output", Source: definition.Source, Models: []providermodels.ModelInfo{}}
	}
	data, marshalErr := controlrecord.MarshalCanonical(catalog)
	if marshalErr != nil || len(data) > providercontract.MaxModelFactsBytes {
		return nil, probefault.ErrNative
	}
	return data, nil
}
