package continuation

import (
	"fmt"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
)

func ContinuationProviderMode(catalog commonprovider.Catalog, provider string) (providercontract.ContinuationMode, error) {
	registration, err := catalog.Lookup(provider)
	if err != nil {
		return "", admissionfailure.WithStage("resolve-continuation-provider", err)
	}
	if registration.Description.Continuation != providercontract.ContinuationNative {
		return "", admissionfailure.WithStage("check-continuation-capability", fmt.Errorf("native continuation unsupported for %s", provider))
	}
	return registration.Description.Continuation, nil
}
