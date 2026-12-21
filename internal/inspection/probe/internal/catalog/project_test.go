package catalog

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/inspection/probe/internal/probefault"
	providermodels "github.com/hishamkaram/delegation-layer/internal/provider/models"
)

func TestModelProjectionContainsPanics(t *testing.T) {
	definition := &providermodels.ModelDiscoveryDefinition{Project: func([]byte, []byte, []byte, bool) (providermodels.ModelCatalog, error) { panic("secret") }}
	if _, err := Project(definition, nil, nil, nil, false); !errors.Is(err, probefault.ErrNative) {
		t.Fatalf("panic escaped: %v", err)
	}
}
