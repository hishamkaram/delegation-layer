package interpretation

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskquota "github.com/hishamkaram/delegation-layer/internal/task/quota"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

// Interpretation contains only the semantic decision; storage owns payload identity.
type Interpretation struct {
	Verdict     string
	Refusal     string
	Session     *tasksession.SessionIdentity
	Usage       []taskusage.UsageMetadata
	Diagnostics []outputdiagnostic.OutputDiagnostic
	Quota       *taskquota.QuotaAdvice
}

func ValidateInterpretation(v Interpretation) error {
	if err := taskquota.ValidateEvidence(v.Quota, v.Verdict == task.VerdictRejected, v.Diagnostics); err != nil {
		return err
	}

	if err := taskusage.ValidateUsageMetadataList(v.Usage); err != nil {
		return err
	}
	if err := outputdiagnostic.ValidateOutputDiagnostics(v.Diagnostics); err != nil {
		return err
	}
	if v.Session != nil {
		if err := tasksession.ValidateSessionIdentity(*v.Session); err != nil {
			return err
		}
	}
	switch v.Verdict {
	case task.VerdictCommitted:
		if v.Refusal != "" {
			return errors.New("committed interpretation has refusal")
		}
	case task.VerdictRejected:
		if v.Refusal == "" {
			return errors.New("rejected interpretation has empty refusal")
		}
	default:
		return recordfault.ErrInvalidEnum
	}
	return nil
}
