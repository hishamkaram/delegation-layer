package outcome

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func TestHistoricalOutcomeWithoutDiagnosticsRemainsValid(t *testing.T) {
	record := OutcomeRecord{
		SchemaVersion:  task.SchemaVersion,
		RootID:         strings.Repeat("a", 32),
		TaskID:         strings.Repeat("b", 32),
		SpecSHA256:     taskdigest.ComputeSHA256([]byte("spec")),
		MetaSHA256:     taskdigest.ComputeSHA256([]byte("meta")),
		Verdict:        task.VerdictRejected,
		EvidenceSHA256: taskdigest.ComputeSHA256([]byte("evidence")),
		Predicate:      predicateref.FixturePredicateRef(),
		Payload:        taskpayload.PayloadDescriptor{Basename: "publish.reject", Length: 1, SHA256: taskdigest.ComputeSHA256([]byte("x"))},
	}
	if err := ValidateOutcomeRecord(&record); err != nil {
		t.Fatal(err)
	}
}
