package inspection_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	"github.com/hishamkaram/delegation-layer/internal/provider/internal/inspectionfixture"
	providermodels "github.com/hishamkaram/delegation-layer/internal/provider/models"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func TestModelDiscoverySnapshotPreservesHistoricalShape(t *testing.T) {
	definition := inspectionfixture.Definition()
	// This is the authored pre-discovery wire representation, independent of
	// the current snapshot implementation. Its bytes bind persisted records.
	historical := []byte(`{"revision":"native-metadata-v1","executable":"/usr/bin/security","executable_sha256":"e81d3b0e9d82feaaf5f6e55bdff24731d7eee08632ffa63801e6397290c5d20a","arguments":["fixed-argument"],"directory":"/workspace","environment":["LANG=C"],"output_limit":1048576}` + "\n")
	snapshot, digest, err := definition.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := controlrecord.MarshalCanonical(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != string(historical) || digest != taskdigest.ComputeSHA256(historical) {
		t.Fatalf("absent discovery changed historical binding: %s digest=%s", encoded, digest)
	}
	definition.Revision = providercontract.ModelsRevision
	definition.Arguments = nil
	definition.Project = nil
	definition.Models = &providermodels.ModelDiscoveryDefinition{Arguments: []string{"models"}, Source: "native", Project: func([]byte, []byte, []byte, bool) (providermodels.ModelCatalog, error) {
		t.Fatal("snapshot invoked projector")
		return providermodels.ModelCatalog{}, nil
	}}
	snapshot, _, err = definition.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	definition.Models.Arguments[0] = "changed"
	if snapshot.Models.Arguments[0] != "models" {
		t.Fatal("snapshot aliases discovery arguments")
	}
	definition.Runtime = &providerinspection.RuntimeProbeDefinition{}
	if _, _, err = definition.Snapshot(); err == nil {
		t.Fatal("ambiguous runtime/discovery accepted")
	}
}
