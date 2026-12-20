package maintenancewake

import (
	"context"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/app/observationdiag"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func ReportDeferral(report func(error), err error) {
	if err != nil {
		observationdiag.Report(report, fmt.Errorf("delegation-layer: task supervisor maintenance deferred: %w", err))
	}
}

// A completed command's maintenance wake has its own existing finite lifetime.
func Report(parent context.Context, observer Observer, td *taskdir.TaskDir, report func(error)) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), lifetimeCustodyReleaseTimeout)
	defer cancel()
	if err := observer.ObserveTask(ctx, td); err != nil {
		observationdiag.Report(report, fmt.Errorf("delegate: task maintenance observation deferred: %w", err))
	}
}
