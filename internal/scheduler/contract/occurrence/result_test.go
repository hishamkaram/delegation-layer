package occurrence

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract/internal/testsupport/contractfixture"
)

func TestResultFactAcceptsExistingDiagnosticCodeContract(t *testing.T) {
	f := ResultFact{TaskID: contractfixture.TaskID, ObservedAt: contractfixture.At(2000), Verdict: "rejected", Code: "adapter_v2_warning", OutcomeSHA256: contractfixture.DigestOf('a')}
	if err := ValidateResultFact(f); err != nil {
		t.Fatalf("valid adapter code faulted schedule: %v", err)
	}
	f.Code = "provider\noutput"
	if err := ValidateResultFact(f); err == nil {
		t.Fatal("control bytes accepted")
	}
}
