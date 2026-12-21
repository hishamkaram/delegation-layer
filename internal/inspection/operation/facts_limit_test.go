package operation

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	projected "github.com/hishamkaram/delegation-layer/internal/inspection/contract/projection"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
)

func TestDiscoveryFactsDoNotWidenHistoricalProjectionLimit(t *testing.T) {
	data := []byte(`{"models":"` + strings.Repeat("a", projected.MaxProjectedFacts) + `"}`)
	if _, err := projected.CanonicalProjectionFacts(data); err == nil {
		t.Fatal("historical limit widened")
	}
	op := &Operation{request: contract.RequestRecord{Binding: contract.Binding{DefinitionRevision: providercontract.ModelsRevision}}}
	if _, err := projected.CanonicalFactsWithin(data, op.factsLimit()); err != nil {
		t.Fatal(err)
	}
	op.request.Binding.DefinitionRevision = "legacy"
	if op.factsLimit() != projected.MaxProjectedFacts {
		t.Fatal("legacy journal limit changed")
	}
	op.request.Binding.DefinitionRevision = providercontract.RuntimeInspectionRevision
	if op.factsLimit() != projected.MaxRuntimeFacts {
		t.Fatal("runtime journal did not reserve space for capability metadata")
	}
	if _, err := projected.CanonicalFactsWithin([]byte(strings.Repeat("a", controlrecord.MaxControlRecordSize)), controlrecord.MaxControlRecordSize/2); err == nil {
		t.Fatal("oversized model facts accepted")
	}
}
