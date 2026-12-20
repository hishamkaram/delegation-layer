package catalogfixture

import (
	"testing"

	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
)

func Native(t *testing.T) commonprovider.Catalog {
	t.Helper()
	catalog, err := commonprovider.NewCatalog(commonprovider.Registration{Description: providercontract.Description{
		ID: "fixture:test", SupportedOptions: []string{providercontract.OptionContinuation}, Continuation: providercontract.ContinuationNative,
	}})
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}
