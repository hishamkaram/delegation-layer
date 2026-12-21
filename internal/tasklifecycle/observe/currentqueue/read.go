package currentqueue

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorenv "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/environment"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/queueidentity"
)

var ErrCurrentSupervisorUnavailable = errors.New("current task supervisor is unavailable; observation did not repair or start it")

type CurrentQueueReader interface {
	ObserveQueue(context.Context, taskfacts.TaskReadRecords, *supervisorreceipt.SupervisorReceipt) (queueobservation.Observation, error)
}

func Read(ctx context.Context, queue CurrentQueueReader, records taskfacts.TaskReadRecords, receipt *supervisorreceipt.SupervisorReceipt) (queueobservation.Observation, error) {
	queueContext, cancelQueue := currentQueueObservationContext(ctx)
	defer cancelQueue()
	observed, err := queue.ObserveQueue(queueContext, records, receipt)
	// Capture expiry before our own cancel and reject even a late nil error.
	return observed, errors.Join(err, queueContext.Err())
}

// Current reads must revalidate their root before releasing even dated facts.
// Reserve at most one second, or a quarter of the remaining total control
// budget, for that final guard. Only the queue phase gets the earlier deadline;
// caller cancellation and the original total deadline remain authoritative.
func currentQueueObservationContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if deadline, finite := ctx.Deadline(); finite {
		if remaining := time.Until(deadline); remaining > 0 {
			reserve := min(time.Second, remaining/4)
			return context.WithDeadline(ctx, deadline.Add(-reserve))
		}
	}
	return context.WithCancel(ctx)
}

// NativeCurrentQueue opens only a validated existing supervisor. It owns and
// joins its finite status command; no returned client escapes this call.
type NativeCurrentQueue struct {
	Root       string
	Options    pueue.Options
	SelectPair pueue.CompatiblePairSelector
}

func (q NativeCurrentQueue) ObserveQueue(ctx context.Context, records taskfacts.TaskReadRecords, receipt *supervisorreceipt.SupervisorReceipt) (observed queueobservation.Observation, resultErr error) {
	options := supervisorenv.OptionsWithEnvironment(q.Options, records.Meta.Environment)
	var client *pueue.Client
	var err error
	if supervisorroot.IsPrivateConfig(q.Root, records.Meta.SupervisorConfig.ConfigPath) {
		client, err = pueue.ProbeSavedPrivateTaskObservation(ctx, q.Root, records.Meta.SupervisorConfig, options, q.SelectPair)
	} else {
		client, err = pueue.BindSaved(ctx, records.Meta.SupervisorConfig, options)
	}
	if client != nil {
		defer func() { resultErr = errors.Join(resultErr, client.CloseAfterPending(resultErr)) }()
	}
	if err != nil {
		return observed, err
	}
	if client == nil {
		return observed, ErrCurrentSupervisorUnavailable
	}
	return client.ReconcileStatus(ctx, queueidentity.TaskIdentity(records.Request, records.Meta, records.SpecSHA256, records.MetaSHA256, receipt))
}
