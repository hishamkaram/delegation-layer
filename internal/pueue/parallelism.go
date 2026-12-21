package pueue

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// SetPrivateDefaultParallelTasksWithBootstrapLock applies one generic Pueue
// default-group parallelism value while the caller owns WithBootstrapLock. It
// returns the bounded post-change group observation and stores no application
// policy evidence.
func (c *Client) SetPrivateDefaultParallelTasksWithBootstrapLock(ctx context.Context, stateRoot string, parallelTasks uint64) (map[string]queuestatus.Group, error) {
	if c == nil || !supervisorroot.IsPrivateConfig(stateRoot, c.binding.ConfigPath) {
		return nil, protocol.ErrConfiguration
	}
	controlContext, cancel, err := c.privateControlContext(ctx)
	if err != nil {
		return nil, err
	}
	defer cancel()
	if _, _, err = c.privateGroups(controlContext); err != nil {
		return nil, prooferr.Classify(protocol.ErrBinding, err)
	}
	if err = c.setPrivateDefaultParallelTasksLocked(controlContext, parallelTasks); err != nil {
		return nil, err
	}
	groups, _, err := c.privateGroups(controlContext)
	if err != nil {
		return nil, prooferr.Classify(protocol.ErrBinding, err)
	}
	group, found := groups["default"]
	if !found || group.ParallelTasks != parallelTasks {
		return nil, fmt.Errorf("%w: private supervisor did not retain default-group parallelism", protocol.ErrBinding)
	}
	return groups, nil
}

func (c *Client) setPrivateDefaultParallelTasksLocked(ctx context.Context, parallelTasks uint64) error {
	if err := c.verifyForPrivateGroupConfiguration(ctx); err != nil {
		return err
	}
	result, err := c.command(ctx, nil, "parallel", strconv.FormatUint(parallelTasks, 10))
	if err != nil {
		if pending := transport.PendingFrom(err); pending != nil {
			settled, waitErr := c.awaitPendingForControl(ctx, pending)
			if waitErr == nil && settled.Err == nil {
				return nil
			}
			result = settled
			err = errors.Join(err, waitErr)
		}
		return prooferr.Classify(protocol.ErrBinding, fmt.Errorf("configure private default-group parallelism: %w", errors.Join(err, result.Err)))
	}
	return nil
}

func (c *Client) verifyForPrivateGroupConfiguration(ctx context.Context) error {
	if err := c.verify(ctx); err != nil {
		return prooferr.Classify(protocol.ErrBinding, fmt.Errorf("verify supervisor before configuring default-group parallelism: %w", err))
	}
	stateRoot, private := supervisorroot.ForConfig(c.binding.ConfigPath)
	if !private {
		return protocol.ErrConfiguration
	}
	return c.authorizePrivateMutationWithLock(stateRoot)
}
