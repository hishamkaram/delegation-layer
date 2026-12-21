package recheck

import (
	"errors"
	"testing"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func TestRecheckAssessmentIDAndReportValidation(t *testing.T) {
	source := predicateref.FixturePredicateRef()
	target := predicateref.PredicateRef{Adapter: "codex:exec", Mode: "read-only", Version: "current", SHA256: taskdigest.ComputeSHA256([]byte("target"))}
	outcomeHash := taskdigest.ComputeSHA256([]byte("outcome"))
	sealHash := taskdigest.ComputeSHA256([]byte("seal"))
	id, err := RecheckAssessmentID(outcomeHash, sealHash, target)
	if err != nil {
		t.Fatal(err)
	}
	report := RecheckReport{
		SchemaVersion:        RecheckSchemaVersion,
		AssessmentID:         id,
		SourceOutcomeSHA256:  outcomeHash,
		SourceSealSHA256:     sealHash,
		SourcePredicate:      source,
		SourceEvidenceSHA256: taskdigest.ComputeSHA256([]byte("evidence")),
		TargetPredicate:      target,
		Status:               RecheckStatusRecovered,
		Result:               &taskpayload.PayloadDescriptor{Basename: "result.txt", Length: 4, SHA256: taskdigest.ComputeSHA256([]byte("done"))},
	}
	if err = ValidateRecheckReport(&report); err != nil {
		t.Fatal(err)
	}
	report.TargetPredicate = source
	if err = ValidateRecheckReport(&report); !errors.Is(err, ErrInvalidRecheck) {
		t.Fatalf("source target loop accepted: %v", err)
	}
}
