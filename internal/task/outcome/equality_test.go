package outcome

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func TestCompareOutcomes(t *testing.T) {
	outA := &OutcomeRecord{
		SchemaVersion:  1,
		RootID:         "root1",
		TaskID:         "task1",
		SpecSHA256:     "spec1",
		MetaSHA256:     "meta1",
		Verdict:        task.VerdictCommitted,
		EvidenceSHA256: "ev1",
		Predicate: predicateref.PredicateRef{
			Adapter: "antigravity:print",
			Mode:    "workspace-write",
			Version: "1.0",
			SHA256:  "pred1",
		},
		Payload: taskpayload.PayloadDescriptor{
			Basename: "result.txt",
			Length:   42,
			SHA256:   "payloadhash",
		},
	}
	outB := *outA
	if !CompareOutcomes(outA, &outB) {
		t.Errorf("expected identical outcomes to compare equal")
	}

	outB.Verdict = task.VerdictRejected
	if CompareOutcomes(outA, &outB) {
		t.Errorf("expected different verdicts to compare unequal")
	}
}
