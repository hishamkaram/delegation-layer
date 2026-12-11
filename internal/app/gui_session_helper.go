package app

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost"
	supervisorcore "github.com/hishamkaram/delegation-layer/internal/supervisor"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
)

// runGUISessionHelperMode serves `delegate-run --gui-session-helper <dir>`,
// the one-shot launchd job that establishes an owner inside the macOS GUI
// login session. launchd discards its output; the relay records its result.
func runGUISessionHelperMode(args []string, deps Dependencies) (int, bool) {
	if len(args) == 0 || args[0] != guisession.HelperMode {
		return 0, false
	}
	if len(args) != 2 {
		return 2, true
	}
	store := deps.storeDependencies()
	err := guisession.RunHelper(context.Background(), args[1], func(ctx context.Context, forwarded guisession.Forwarded) (_ infrastructure.EstablishedOwner, resultErr error) {
		target, err := openStoreContext(ctx, forwarded.Root, store, false)
		if err != nil {
			return infrastructure.EstablishedOwner{}, fmt.Errorf("%w: %w", infrastructure.ErrForwardedStateUnreadable, err)
		}
		defer func() { resultErr = errors.Join(resultErr, target.Close()) }()
		if target.RootID != forwarded.RootID {
			return infrastructure.EstablishedOwner{}, fmt.Errorf("%w: %w", infrastructure.ErrForwardedStateUnreadable, infrastructure.ErrIdentity)
		}
		return infrastructurehost.EstablishForwarded(ctx, target, store.runnerExecutable, forwarded.Establishment)
	}, guiSessionHelperFailureReason)
	if err != nil {
		log.Printf("delegate: GUI session helper: %v", err)
		return 1, true
	}
	return 0, true
}

// guiSessionHelperFailureReason classifies a helper's establishment failure
// for its caller: the supervisor's own classification first, so a deadline
// stays an observation failure, then the helper's unreadable target state.
func guiSessionHelperFailureReason(err error) string {
	if reason := supervisorcore.FailureReason(err); reason != "" {
		return reason
	}
	if errors.Is(err, infrastructure.ErrForwardedStateUnreadable) {
		return string(infrastructure.PreparationReasonStateUnreadable)
	}
	return ""
}
