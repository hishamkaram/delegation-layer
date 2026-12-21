package setup

import (
	"time"

	guardiancontainment "github.com/hishamkaram/delegation-layer/internal/guardian/containment"
	guardianbackoff "github.com/hishamkaram/delegation-layer/internal/guardian/internal/backoff"
	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
)

const defaultLifetimeGuardianStopPoll = time.Second

// Resolve supplies production defaults and validates the complete configuration.
func Resolve(options Options) (Options, error) {
	if options.CleanupTimeout == 0 {
		options.CleanupTimeout = guardiancontainment.DefaultCleanupTimeout
	}
	if options.UserStop != nil && options.StopPoll == 0 {
		options.StopPoll = defaultLifetimeGuardianStopPoll
	}
	if options.OwnerKind == "" {
		options.OwnerKind = lifetimerecord.LifetimeOwnerTask
	}
	if options.PlanFactory == nil {
		options.PlanFactory = lifetime.Prepare
	}
	if options.ScopeFactory == nil {
		options.ScopeFactory = func(plan lifetimeplan.Plan) (Scope, error) {
			return lifetime.CreatePrepared(plan)
		}
	}
	if options.BootID == nil {
		options.BootID = func() (string, error) {
			return bootid.Current()
		}
	}
	options = withWorkerProcessDefaults(options)
	options.WaitRecordRetry = guardianbackoff.RecordRetry(options.WaitRecordRetry)
	options.TerminationRecordRetry = guardianbackoff.RecordRetry(options.TerminationRecordRetry)
	options.FinalizationBackoff = guardianbackoff.Resolve(options.FinalizationBackoff)
	if options.Now == nil {
		options.Now = time.Now
	}
	if options.ReportStageCleanup == nil {
		options.ReportStageCleanup = discardStageCleanup
	}
	options.StartupDeadline = StartupDeadline(options)
	if err := validateLifetimeGuardianOptions(options); err != nil {
		return Options{}, err
	}
	return options, nil
}

// discardStageCleanup is the default for an owner without a diagnostic sink;
// the production guardian process installs one.
func discardStageCleanup(error) {}
