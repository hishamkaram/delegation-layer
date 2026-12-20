package resultrecord_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	opjournal "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	projected "github.com/hishamkaram/delegation-layer/internal/inspection/contract/projection"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providermodels "github.com/hishamkaram/delegation-layer/internal/provider/models"
)

func TestModelCatalogSurvivesInspectionJournalAndProof(t *testing.T) {
	store, request, binding := opfixture.New(t)
	binding.DefinitionRevision = providercontract.ModelsRevision
	op, err := opjournal.OpenOperation(store, request, binding, time.Unix(100, 0))
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, op.Close()) })
	catalog := providermodels.ModelCatalog{Status: "available", ReasonCode: "ok", Complete: true, Source: "test"}
	for i := range 100 {
		catalog.Models = append(catalog.Models, providermodels.ModelInfo{ID: fmt.Sprintf("model-%d", i), Name: strings.Repeat("n", 40)})
	}
	data, err := controlrecord.MarshalCanonical(catalog)
	opfixture.Must(t, err)
	if len(data) <= projected.MaxProjectedFacts {
		t.Fatal("fixture does not exceed historical limit")
	}
	permit, err := op.ClaimStart(time.Unix(101, 0))
	opfixture.Must(t, err)
	opfixture.Must(t, permit.Consume())
	opfixture.Must(t, op.RecordReceipt(42))
	opfixture.Must(t, op.Complete(contract.ResultEligible, data, time.Unix(102, 0)))
	if _, err = op.ReadProof(); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("missing supervisor observation accepted")
	}
	opfixture.Must(t, op.RecordWorkerSuccess(42))
	reloaded, err := opjournal.LoadOperation(store, request.TaskID)
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, reloaded.Close()) })
	facts, err := reloaded.ReadProof()
	opfixture.Must(t, err)
	expected, err := projected.CanonicalFactsWithin(data, providercontract.MaxModelFactsBytes)
	opfixture.Must(t, err)
	if !bytes.Equal(facts, expected) {
		t.Fatal("model catalog changed across journal recovery")
	}
}
