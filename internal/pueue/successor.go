package pueue

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfacts"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationphase"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationref"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoveryconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// ScopePrivateTask preserves a task's immutable supervisor binding while the
// client controls its proven active successor. The client must still be owned
// exclusively by its preparer; after this one-time scope, observations report
// the durable task binding and commands use the unchanged runtime generation.
func (c *Client) ScopePrivateTask(ctx context.Context, stateRoot string, saved supervisorref.SupervisorRef) error {
	if c == nil {
		return protocol.ErrConfiguration
	}
	if c.binding != c.runtimeBinding {
		return protocol.ErrBinding
	}
	current, found, err := ResolvePrivateSupervisorSuccessor(ctx, stateRoot, saved)
	if err != nil {
		return err
	}
	if !found || !generationref.Matches(current, c.runtimeBinding) {
		return errors.Join(protocol.ErrBinding, protocol.ErrPrivateSupervisorMigrationRequired)
	}
	c.binding = saved
	return nil
}

// ResolvePrivateSupervisorSuccessor observes the exact live published binding
// or a completed, connected migration from saved. It never repairs or starts
// a supervisor.
func ResolvePrivateSupervisorSuccessor(ctx context.Context, stateRoot string, saved supervisorref.SupervisorRef) (current supervisorref.SupervisorRef, found bool, resultErr error) {
	resultErr = WithSupervisorLeaseContext(ctx, stateRoot, func(lockedContext context.Context) error {
		var err error
		current, found, err = generationhistory.ResolveWithLock(lockedContext, stateRoot, saved)
		return err
	})
	return current, found, resultErr
}

// A task-status cache is only a row observation. Revalidate the canonical
// generation inside its SH lease before either reusing or publishing rows.
func (c *Client) verifyPrivateTaskObservationWithLock(ctx context.Context, stateRoot string) error {
	current, found, err := generationfacts.Resolve(ctx, stateRoot, c.binding, generationphase.TaskRead)
	if err != nil {
		return err
	}
	if !found {
		return protocol.ErrPrivateSupervisorMigrationRequired
	}
	if supervisorref.SameSupervisorIdentity(c.runtimeBinding, current) {
		return ctx.Err()
	}
	matches, err := recoveryconfig.RuntimeMatchesPublished(stateRoot, c.runtimeBinding, current)
	if err != nil {
		return err
	}
	if !matches {
		return errors.Join(protocol.ErrBinding, protocol.ErrPrivateSupervisorMigrationRequired)
	}
	return ctx.Err()
}
