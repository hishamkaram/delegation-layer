package pueue

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/pueue/controlenv"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/repairconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/runnerplan"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/repaireditor"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// ReplaceQueuedRunnerCommands updates matching queued private tasks. Pueue's
// editor locks each task while the exact command comparison and replacement
// run, and running tasks are never stopped or rewritten. Already-current
// commands only require a shared supervisor lease.
func (c *Client) ReplaceQueuedRunnerCommands(ctx context.Context, replacements []protocol.RunnerCommandReplacement) (resultErr error) {
	if len(replacements) == 0 {
		return nil
	}
	if c == nil {
		return protocol.ErrConfiguration
	}
	if ctx == nil {
		return context.Canceled
	}
	ctx, cancel := context.WithTimeout(ctx, RunnerCommandUpgradeTimeout)
	defer cancel()
	byID, err := runnerplan.Index(c.binding.ConfigPath, replacements)
	if err != nil {
		return err
	}
	current, err := c.queuedRunnerCommandsCurrent(ctx, replacements[0].RootPath, byID)
	if err != nil || current {
		return err
	}
	lock, err := acquireBootstrapLock(ctx, filepath.Join(replacements[0].RootPath, ".supervisor", "bootstrap.lock"))
	if err != nil {
		return err
	}
	defer func() { finishPrivateBootstrap(&lock, &resultErr) }()
	ctx = withControlLockLease(ctx, lock)
	// The shared observation only chose whether to take this lock. Replan from
	// a fresh exclusive snapshot before authorizing any numeric-ID mutation.
	snapshot, err := c.Snapshot(ctx)
	if err != nil {
		return err
	}
	plans, err := runnerplan.Build(snapshot, byID)
	if err != nil {
		return err
	}
	if len(plans) == 0 {
		return nil
	}
	if err = c.authorizePrivateMutationWithLock(replacements[0].RootPath); err != nil {
		return err
	}
	if err = applyQueuedRunnerCommandPlans(ctx, c, snapshot, plans); err != nil {
		return err
	}
	snapshot, err = c.Snapshot(ctx)
	if err != nil {
		return err
	}
	return runnerplan.Verify(snapshot, plans)
}

func (c *Client) queuedRunnerCommandsCurrent(ctx context.Context, root string, replacements map[int64]protocol.RunnerCommandReplacement) (bool, error) {
	current := false
	err := WithSupervisorLeaseContext(ctx, root, func(lockedContext context.Context) error {
		snapshot, err := c.Snapshot(lockedContext)
		if err != nil {
			return err
		}
		plans, err := runnerplan.Build(snapshot, replacements)
		if err != nil {
			return err
		}
		current = len(plans) == 0
		return nil
	})
	return current, err
}

func applyQueuedRunnerCommandPlans(ctx context.Context, c *Client, snapshot queuestatus.QueueSnapshot, plans map[int64]runnerplan.Plan) error {
	ids := runnerplan.SortedIDs(plans)
	for _, numericID := range ids {
		plan := plans[numericID]
		if err := applyQueuedRunnerCommandPlan(ctx, c, snapshot, numericID, plan); err != nil {
			var inFlight *InFlightError
			if errors.As(err, &inFlight) {
				return err
			}
			current, snapshotErr := c.Snapshot(ctx)
			if snapshotErr != nil {
				return errors.Join(err, snapshotErr)
			}
			complete, reconcileErr := runnerplan.Complete(current, plan)
			if reconcileErr != nil {
				return errors.Join(err, reconcileErr)
			}
			if !complete {
				return err
			}
		}
	}
	return nil
}

func applyQueuedRunnerCommandPlan(ctx context.Context, c *Client, snapshot queuestatus.QueueSnapshot, numericID int64, plan runnerplan.Plan) error {
	expected, replacement, apply, err := runnerplan.Edit(snapshot, numericID, plan)
	if err != nil || !apply {
		return err
	}
	return c.replaceQueuedRunnerCommand(ctx, numericID, expected, replacement)
}

func (c *Client) replaceQueuedRunnerCommand(ctx context.Context, numericID int64, expected, replacement string) error {
	if err := c.verify(ctx); err != nil {
		return err
	}
	if c.options.ControlOwnerExecutable != "" {
		return c.replaceManagedRunnerCommand(ctx, numericID, expected, replacement)
	}
	configPath, err := repairconfig.Legacy(filepath.Dir(c.runtimeBinding.ConfigPath), c.runtimeBinding.ConfigPath, c.runtimeBinding.ConfigDigest)
	if err != nil {
		return err
	}
	editClient := *c
	editClient.runtimeBinding.ConfigPath = configPath
	editClient.options = c.options
	editClient.options.Environment = repaireditor.LegacyEnvironment(controlenv.ForCommand(c.options.Environment), strconv.FormatInt(numericID, 10), expected, replacement)
	if _, err = editClient.command(ctx, nil, "edit", strconv.FormatInt(numericID, 10)); err != nil {
		return prooferr.Classify(protocol.ErrBinding, fmt.Errorf("edit queued runner command: %w", err))
	}
	return nil
}

// Managed repair retains the existing exact row/command and pinned-parent
// checks. The native generation owner retains the CLI through its sole Wait.
func (c *Client) replaceManagedRunnerCommand(ctx context.Context, numericID int64, expected, replacement string) error {
	root, private := supervisorroot.ForConfig(c.runtimeBinding.ConfigPath)
	if !private {
		return protocol.ErrConfiguration
	}
	parent, err := repaireditor.Pin(root)
	if err != nil {
		return err
	}
	if filepath.Dir(c.runtimeBinding.ConfigPath) != parent.Path() {
		return protocol.ErrBinding
	}
	configPath, err := repairconfig.Managed(parent.Path(), c.runtimeBinding.ConfigPath, c.runtimeBinding.ConfigDigest, c.options.ControlOwnerExecutable)
	if err != nil {
		return err
	}
	editClient := *c
	editClient.runtimeBinding.ConfigPath = configPath
	editClient.options = c.options
	editClient.options.Environment = parent.Environment(controlenv.ForCommand(c.options.Environment), root, strconv.FormatInt(numericID, 10), expected, replacement)
	if _, err = editClient.command(ctx, nil, "edit", strconv.FormatInt(numericID, 10)); err != nil {
		return prooferr.Classify(protocol.ErrBinding, fmt.Errorf("edit queued runner command: %w", err))
	}
	return nil
}
