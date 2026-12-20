package runtime

import (
	"context"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/quota"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	runfailure "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/failure"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/reconciliation"
)

func (l *loop) reconciler() reconciliation.Runner {
	return reconciliation.Runner{Store: l.config.Store, Clock: l.config.Clock, Evidence: l.config.Evidence, NewNotificationID: l.config.NewNotificationID, Hooks: l.config.Hooks, Report: l.event}
}

func (l *loop) startReliability(ctx context.Context) {
	store, ok := l.config.Store.(contract.ReliabilityStore)
	if !ok || l.config.Evidence == nil || l.reliabilityRunning || l.config.Clock.Now().Before(l.reliabilityAt) {
		return
	}
	l.reliabilityRunning = true
	after := l.reliabilityAfter
	notificationAfter := l.notificationAfter
	l.workers.Go(func() {
		result := l.reconciler().Page(ctx, store, after, notificationAfter)
		// Exactly one reliability worker exists and this mailbox has its own slot.
		// Shutdown may join before receiving; the send cannot depend on the loop.
		l.reliabilityResults <- result
	})
}

func (l *loop) finishReliability(result reconciliation.Result) error {
	l.reliabilityRunning = false
	l.reliabilityAfter = result.After
	l.notificationAfter = result.NotificationAfter
	if !result.NotificationMore {
		l.notificationAfter = ""
	}
	if !result.More {
		l.reliabilityAfter = ""
	}
	if !result.More && !result.NotificationMore {
		l.reliabilityAt = l.config.Clock.Now().Add(IdleInterval)
	}
	if result.Err != nil && !runfailure.CancellationOnly(result.Err) {
		return fmt.Errorf("scheduler reliability reconciliation: %w", result.Err)
	}
	return nil
}

func (l *loop) quotaSkip(ctx context.Context, summary *contract.ScheduleSummary) (bool, error) {
	span, proceed, err := quota.Evaluate(ctx, l.config.Store, l.config.Clock, *summary)
	if span == nil {
		return proceed, err
	}
	return l.skipTick(ctx, summary, *span)
}
