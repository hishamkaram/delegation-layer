package guihelper

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/helper"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/launchd"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
)

// Run serves `delegate-run --gui-session-helper <dir>`,
// the one-shot launchd job that establishes an owner inside the macOS GUI
// login session. launchd discards its output; the relay records its result.
func Run(args []string, prepare func() (func(context.Context, string, bool) (*taskdir.Store, error), string)) (int, bool) {
	if len(args) == 0 || args[0] != launchd.HelperMode {
		return 0, false
	}
	if len(args) != 2 {
		return 2, true
	}
	open, runner := prepare()
	err := helper.RunHelper(context.Background(), args[1], func(ctx context.Context, forwarded helper.Forwarded) (_ infrapreparation.EstablishedOwner, resultErr error) {
		target, err := open(ctx, forwarded.Root, false)
		if err != nil {
			return infrapreparation.EstablishedOwner{}, fmt.Errorf("%w: %w", infrastructure.ErrForwardedStateUnreadable, err)
		}
		defer func() { resultErr = errors.Join(resultErr, target.Close()) }()
		if target.RootID != forwarded.RootID {
			return infrapreparation.EstablishedOwner{}, fmt.Errorf("%w: %w", infrastructure.ErrForwardedStateUnreadable, infraorigin.ErrIdentity)
		}
		return infrastructurehost.EstablishForwarded(ctx, target, runner, forwarded.Establishment)
	}, failureReason)
	if err != nil {
		log.Printf("delegate: GUI session helper: %v", err)
		return 1, true
	}
	return 0, true
}

// failureReason classifies a helper's establishment failure
// for its caller: the supervisor's own classification first, so a deadline
// stays an observation failure, then the helper's unreadable target state.
func failureReason(err error) string {
	if reason := diagnostic.FailureReason(err); reason != "" {
		return reason
	}
	if errors.Is(err, infrastructure.ErrForwardedStateUnreadable) {
		return string(infrapreparation.PreparationReasonStateUnreadable)
	}
	return ""
}
