package scheduleresult

import (
	"testing"
	"time"

	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	"github.com/hishamkaram/delegation-layer/internal/task"
	authdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/authentication"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
)

func TestSchedulerAuthenticationAttributionPrecedesOptionalUsage(t *testing.T) {
	outcome := &taskoutcome.OutcomeRecord{Verdict: task.VerdictRejected, Diagnostics: []outputdiagnostic.OutputDiagnostic{{Code: "optional_usage_unavailable", Message: "optional"}, authdiagnostic.ProviderAuthenticationFailureDiagnostic()}}
	if got := rejectionCode(outcome, nil); got != "provider_authentication_failed" {
		t.Fatalf("attribution=%s", got)
	}
	attempt := &scheduleoccurrence.AttemptFailure{Code: "admission_failed"}
	if got := rejectionCode(outcome, attempt); got != attempt.Code {
		t.Fatalf("attempt priority lost: %s", got)
	}
	outcome.Diagnostics = append(outcome.Diagnostics, outputdiagnostic.OutputDiagnostic{Code: "provider_quota_exhausted", Message: "quota"})
	if got := rejectionCode(outcome, attempt); got != "provider_quota_exhausted" {
		t.Fatalf("quota priority lost: %s", got)
	}
}

// TestSchedulerReportsTheCauseBeforeAnyWarning uses the order every provider
// publishes: the diagnostic that explains the rejection, then the warnings.
func TestSchedulerReportsTheCauseBeforeAnyWarning(t *testing.T) {
	for _, codes := range [][]string{
		{"permission_refused", "optional_usage_unavailable"},
		{"empty_output", "answer_message_boundary_unavailable", "question_unshown"},
		{"invalid_output"},
	} {
		outcome := &taskoutcome.OutcomeRecord{Verdict: task.VerdictRejected}
		for _, code := range codes {
			outcome.Diagnostics = append(outcome.Diagnostics, outputdiagnostic.OutputDiagnostic{Code: code, Message: code})
		}
		if got := rejectionCode(outcome, nil); got != codes[0] {
			t.Fatalf("diagnostics %v attributed to %s", codes, got)
		}
		if got := rejectionCode(outcome, &scheduleoccurrence.AttemptFailure{Code: "admission_failed"}); got != "admission_failed" {
			t.Fatalf("diagnostics %v hid the attempt failure: %s", codes, got)
		}
	}
	if got := rejectionCode(&taskoutcome.OutcomeRecord{Verdict: task.VerdictRejected}, nil); got != "provider_output_rejected" {
		t.Fatalf("unexplained rejection=%s", got)
	}
}

func TestSchedulerQuotaResetOutsideStorageDomainIsIgnored(t *testing.T) {
	for _, value := range []string{"9999-12-31T23:59:59Z", "0001-01-01T00:00:00Z", "bad"} {
		if got := quotaReset(value); !got.IsZero() {
			t.Fatalf("unsafe quota advice %q: %v", value, got)
		}
	}
	value := "2030-01-01T00:00:00Z"
	if got := quotaReset(value); got.IsZero() || got.Format(time.RFC3339Nano) != value {
		t.Fatalf("valid future reset lost: %v", got)
	}
}
