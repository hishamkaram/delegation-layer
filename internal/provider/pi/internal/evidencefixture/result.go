package evidencefixture

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
)

type Result struct {
	Interpretation taskinterpretation.Interpretation
	Answer         string
}

func RequireCommitted(t *testing.T, result Result, answer string) {
	t.Helper()
	if result.Interpretation.Verdict != task.VerdictCommitted || result.Interpretation.Refusal != "" || result.Answer != answer {
		t.Fatalf("result=%+v answer=%q want committed %q", result.Interpretation, result.Answer, answer)
	}
}

func RequireRejected(t *testing.T, result Result, refusal string) {
	t.Helper()
	if result.Interpretation.Verdict != task.VerdictRejected || result.Interpretation.Refusal != refusal || result.Answer != "" {
		t.Fatalf("result=%+v answer=%q want rejected %q with no answer", result.Interpretation, result.Answer, refusal)
	}
}
