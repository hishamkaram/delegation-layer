package contract

import (
	"context"
	"time"

	schedulehealth "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/health"
	schedulehookcontract "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/hook"
	schedulequota "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/quota"

	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
)

// ReliabilityStore owns durable operational projections. It is separate from
// Store so existing minimal scheduler consumers need not implement new policy.
type ReliabilityStore interface {
	RecordAttempt(context.Context, string, scheduleoccurrence.AttemptFailure) error
	RecordResult(context.Context, scheduleoccurrence.ResultFact) error
	ReconciliationPage(context.Context, string, string, int) ([]scheduleoccurrence.Occurrence, bool, error)
	Health(context.Context, string, time.Time) (schedulehealth.Health, error)
	QuotaPolicy(context.Context, string) (schedulequota.QuotaPolicy, error)
	SetQuotaPolicy(context.Context, string, schedulequota.QuotaPolicy) error
	QuotaHold(context.Context, string) (*schedulequota.QuotaHold, error)
	ConsiderQuotaHold(context.Context, string, time.Time) error
	ReconsiderQuotaHolds(context.Context, string, time.Time) error
	ResumeWithHold(context.Context, string, time.Time) error
	ClaimNotification(context.Context, string, string, time.Time) (*schedulehookcontract.Notification, error)
	FinishNotification(context.Context, string, string) error
}
