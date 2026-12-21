package stream

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	clprojectionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/projectionfixture"
	clregistryfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/registryfixture"
	clquota "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream/internal/quota"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// TestProjectionRevisionKeepsItsRecordedInterpretation replays sealed streams
// through the recorded projection references: follow-up answers are framed as
// under the current revision, but a failed final request stays malformed and
// never reports a quota, while the current revision keeps its corrected
// provider-failure and quota classification.
func TestProjectionRevisionKeepsItsRecordedInterpretation(t *testing.T) {
	registry := clregistryfixture.New(t, Interpreters())
	for _, revision := range clprojectionfixture.All() {
		frozen, err := registry.Resolve(clprojectionfixture.Reference(revision.Mode, revision.Version, revision.Digest))
		if err != nil {
			t.Fatalf("%s recorded projection reference is not registered: %v", revision.Mode, err)
		}
		current := NewInterpreter(revision.Mode)
		lines := followUpTraceForMode(revision.Mode)
		for _, v := range []predicate.Interpreter{frozen, current} {
			if committed, answer := evaluateWriteTrace(t, v, lines); committed.Verdict != task.VerdictCommitted || answer != expectedResponses(t, lines) {
				t.Fatalf("%s %s did not frame follow-up answers: %+v answer=%q", revision.Mode, v.Reference().SHA256, committed, answer)
			}
		}
		failed := []string{interactiveInitLine(revision.Mode), rateLimitLine("rejected"), apiErrorResult(`,"result_index":0`)}
		historical, answer := evaluateQuotaTrace(t, frozen, failed, 0)
		if historical.Verdict != task.VerdictRejected || historical.Refusal != refusalMalformed || answer != "" ||
			len(historical.Diagnostics) == 0 || historical.Diagnostics[0] != claudeCurrentDiagnostic(refusalMalformed) {
			t.Fatalf("%s projection revision reclassified a failed final request: %+v", revision.Mode, historical)
		}
		exited, answer := evaluateQuotaTrace(t, frozen, failed, 1)
		requireQuotaRejection(t, exited, answer, genericProviderFailure())
		for _, exitCode := range []int{0, 1} {
			corrected, correctedAnswer := evaluateQuotaTrace(t, current, failed, exitCode)
			requireQuotaRejection(t, corrected, correctedAnswer, clquota.Diagnostic())
		}
	}
}
