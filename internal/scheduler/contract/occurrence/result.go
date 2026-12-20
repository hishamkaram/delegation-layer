package occurrence

import (
	"errors"
	"fmt"
	"time"

	scheduleinstant "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/instant"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract/internal/scheduleid"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

// ResultFact is a derived projection of validated local evidence. Unknown facts
// may later resolve; the task outcome remains authoritative.
type ResultFact struct {
	TaskID         string
	ObservedAt     time.Time
	Verdict        string
	Code           string
	OutcomeSHA256  string
	QuotaNotBefore time.Time
}

func ValidateResultFact(f ResultFact) error {
	if err := scheduleid.Validate(f.TaskID); err != nil {
		return err
	}
	if err := scheduleinstant.ValidateInstant("result observation", f.ObservedAt); err != nil {
		return err
	}
	switch f.Verdict {
	case "unknown", "committed", "rejected", "not_created", "closed_without_outcome":
	default:
		return errors.New("invalid schedule result verdict")
	}
	if f.Code != "" {
		if err := outputdiagnostic.ValidateOutputDiagnostic(outputdiagnostic.OutputDiagnostic{Code: f.Code, Message: "Schedule occurrence did not commit."}); err != nil {
			return err
		}
	}
	if f.Verdict == "committed" || f.Verdict == "rejected" {
		if err := taskdigest.ValidateSHA256(f.OutcomeSHA256); err != nil {
			return fmt.Errorf("terminal projection outcome: %w", err)
		}
	}
	if !f.QuotaNotBefore.IsZero() {
		if f.Verdict != "rejected" || f.Code != "provider_quota_exhausted" {
			return errors.New("quota advice requires quota rejection")
		}
		return scheduleinstant.ValidateInstant("quota reset", f.QuotaNotBefore)
	}
	return nil
}
