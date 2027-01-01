package continuation

import (
	"errors"
	"fmt"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/config"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
)

func ContinuationProviderMode(catalog commonprovider.Catalog, provider string) (providercontract.ContinuationMode, error) {
	registration, err := catalog.Lookup(provider)
	if errors.Is(err, config.ErrUnsupportedProvider) {
		err = &RecordedProviderError{provider: provider, cause: err}
	}
	if err != nil {
		return "", admissionfailure.WithStage("resolve-continuation-provider", err)
	}
	if registration.Description.Continuation != providercontract.ContinuationNative {
		return "", admissionfailure.WithStage("check-continuation-capability", fmt.Errorf("native continuation unsupported for %s", provider))
	}
	return registration.Description.Continuation, nil
}
