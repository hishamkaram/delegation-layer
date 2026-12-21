package resultrecord_test

import (
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	projected "github.com/hishamkaram/delegation-layer/internal/inspection/contract/projection"
	opjournal "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
)

func TestRuntimeCapabilityMetadataFitsInspectionJournalBudget(t *testing.T) {
	store, request, binding := opfixture.New(t)
	binding.DefinitionRevision = providercontract.RuntimeInspectionRevision
	binding.CapabilitySHA256 = strings.Repeat("a", 64)
	op, err := opjournal.OpenOperation(store, request, binding, time.Unix(100, 0))
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, op.Close()) })

	facts, err := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{
		Executable:       "/usr/bin/provider",
		Version:          strings.Repeat("v", 4000),
		SHA256:           strings.Repeat("b", 64),
		CapabilitySHA256: strings.Repeat("c", 64),
	}, nil)
	opfixture.Must(t, err)
	if len(facts) <= projected.MaxProjectedFacts || len(facts) > projected.MaxRuntimeFacts {
		t.Fatalf("runtime facts length=%d, want (%d,%d]", len(facts), projected.MaxProjectedFacts, projected.MaxRuntimeFacts)
	}
	permit, err := op.ClaimStart(time.Unix(101, 0))
	opfixture.Must(t, err)
	opfixture.Must(t, permit.Consume())
	opfixture.Must(t, op.RecordReceipt(42))
	opfixture.Must(t, op.Complete(contract.ResultEligible, facts, time.Unix(102, 0)))
	opfixture.Must(t, op.RecordWorkerSuccess(42))
	stored, err := op.ReadProof()
	opfixture.Must(t, err)
	if string(stored) != string(facts) {
		t.Fatal("runtime capability facts changed across journal persistence")
	}
}
