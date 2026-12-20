package pueue

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/callbackedit"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/controlpin"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfacts"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoveryconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// Explicit migration owns this config transition before any target is
// accepted. The existing recovery alias retains the exact predecessor bytes;
// interrupted preparation therefore resumes through the normal alias path.
func preparePrivateInstalledCallback(ctx context.Context, root string, candidate *Client) (*Client, error) {
	if candidate == nil {
		return nil, protocol.ErrConfiguration
	}
	if pending, err := generationhistory.Pending(root); err != nil || pending {
		return candidate, err
	}
	data, err := recordfile.Read(candidate.binding.ConfigPath, protocol.MaxControlBytes)
	if err != nil {
		return nil, err
	}
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	replacement, changed, err := callbackedit.InstalledCallback(data, base, candidate.options.PrivateTerminalEventRunner)
	if err != nil {
		return candidate, err
	}
	if !changed {
		// A previous config rename may have committed before its directory
		// barrier failed. Its durable predecessor alias owns that retry.
		if syncErr := syncPreparedPrivateCallback(root, base); syncErr != nil {
			return nil, syncErr
		}
		return candidate, nil
	}
	published, found, err := bindingrecord.Read(root)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("%w: complete canonical predecessor is required for callback migration", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	return candidate.preparePrivateCallbackTransition(ctx, root, published, data, replacement)
}

func (c *Client) preparePrivateCallbackTransition(ctx context.Context, root string, published supervisorref.SupervisorRef, data, replacement []byte) (_ *Client, resultErr error) {
	options := c.options
	options.RuntimeClientExecutable = c.runtimeBinding.ClientExecutable
	previous, err := BindSaved(ctx, published, options)
	recoveryOwned, stopRecoveryOnFailure := false, false
	if previous != nil {
		defer func() {
			if resultErr != nil && stopRecoveryOnFailure {
				resultErr = errors.Join(resultErr, previous.StopRecovered(ctx, options.ObservationTimeout, resultErr))
			}
			resultErr = errors.Join(resultErr, previous.CloseAfterPending(resultErr))
		}()
	}
	if err != nil {
		return nil, err
	}
	recovered, started, err := c.recoverPrivateCallbackPredecessor(ctx, root, published, previous)
	if err != nil {
		return nil, err
	}
	if recovered != previous {
		closeErr := previous.CloseAfterPending(nil)
		previous, recoveryOwned = recovered, started
		if closeErr != nil {
			return nil, closeErr
		}
	}
	if err = c.authorizePrivateMigrationQueue(ctx, root, previous); err != nil {
		return nil, err
	}
	stopRecoveryOnFailure = recoveryOwned
	if err = previous.PersistPrivateRecoveryBindingContext(ctx, root); err != nil {
		return nil, err
	}
	if recoveryOwned {
		// A later config rename invalidates the primary transport. Preserve the
		// recovery owner's stop path through its already-persisted exact alias.
		transport, bindErr := c.bindPreparedPrivateCallbackAlias(ctx, root, published)
		if bindErr != nil {
			return nil, bindErr
		}
		closeErr := previous.CloseAfterPending(nil)
		previous = transport
		if closeErr != nil {
			return nil, closeErr
		}
	}
	if err = c.replacePrivateInstalledCallback(ctx, root, data, replacement); err != nil {
		return nil, err
	}
	return c.bindPrivateInstalledCallback(ctx)
}

func (c *Client) bindPreparedPrivateCallbackAlias(ctx context.Context, root string, published supervisorref.SupervisorRef) (*Client, error) {
	alias, present, err := recoveryconfig.ReadBinding(root)
	if err != nil || !present {
		return nil, prooferr.Classify(protocol.ErrBinding, err)
	}
	return bindPrivateRecoveryTransport(ctx, alias, published, c.runtimeBinding.ClientExecutable, c.runtimeBinding.DaemonExecutable, c.options)
}

// Offline state can refuse recovery, never authorize migration writes. Only
// the live queue check after the existing recovery owner returns does that.
func (c *Client) recoverStoppedPrivateCallback(ctx context.Context, root string, published supervisorref.SupervisorRef, previous *Client) (*Client, bool, error) {
	if published.ExecutableIdentity != execidentity.ExecutableIdentityInstalledPathV1 {
		return previous, false, nil
	}
	facts, err := generationfacts.Load(root)
	if err != nil {
		return nil, false, err
	}
	complete, err := facts.Complete(published, facts.AliasPresent && facts.Alias.Matches(published))
	if err != nil || !complete || facts.AliasPublishing || facts.AliasPublicationErr != nil {
		return previous, false, errors.Join(err, facts.AliasPublicationErr)
	}
	if err = refusePendingPrivateRestart(root); err != nil {
		return nil, false, err
	}
	missing, err := PrivateSupervisorPairMissing(published)
	if err != nil || !missing {
		return previous, false, err
	}
	observation, err := previous.availableForTransition(ctx, true)
	if err != nil || observation.ready() {
		return previous, false, err
	}
	if err = previous.requireStoppedPrivateCallback(observation); err != nil {
		return nil, false, err
	}
	if err = c.checkStoppedPrivateCallbackRestore(ctx, root, published, previous); err != nil {
		return nil, false, err
	}
	return RecoverSavedWithPair(ctx, root, published, c.runtimeBinding.ClientExecutable, c.runtimeBinding.DaemonExecutable, c.options)
}

func (c *Client) requireStoppedPrivateCallback(observation PrivateEndpointObservation) error {
	if observation.State() != PrivateEndpointAbsent && observation.State() != PrivateEndpointRefused {
		return recoveryfault.Migration("predecessor_pair_unavailable", protocol.ErrBinding)
	}
	pid, recorded, err := c.privateDaemonPID()
	if err != nil {
		return recoveryfault.Migration("predecessor_pair_unavailable", err)
	}
	if !recorded {
		if observation.State() == PrivateEndpointAbsent {
			return nil
		}
		return recoveryfault.Migration("predecessor_pair_unavailable", observation.projectedError())
	}
	_, present, err := c.inspectProcessIdentity(pid)
	if err != nil || present {
		return recoveryfault.Migration("predecessor_pair_unavailable", prooferr.Classify(protocol.ErrBinding, err))
	}
	return nil
}

func (c *Client) checkStoppedPrivateCallbackRestore(ctx context.Context, root string, published supervisorref.SupervisorRef, previous *Client) error {
	pin, err := controlpin.Read(ctx, root)
	if err != nil {
		return err
	}
	resolution, err := previous.resolution()
	if err != nil {
		return err
	}
	restore, err := ObservePrivateRestore(ctx, pin, published, resolution)
	if err != nil {
		return err
	}
	if restore.Presence() != PrivateRestorePresent {
		return recoveryfault.Migration("predecessor_pair_unavailable", protocol.ErrPrivateRestoreLayout)
	}
	if _, err = c.authorizePrivateMigrationJobs(ctx, root, published, restore.Snapshot().Jobs); err != nil {
		if prooferr.AllErrorCauses(err, func(leaf error) bool { return prooferr.DecisionIs(leaf, ErrPrivateSupervisorMigrationBusy) }) &&
			!prooferr.AnyErrorNode(err, func(node error) bool {
				_, retained := node.(interface{ RetainsResidentCleanup() })
				return retained
			}) {
			// A stopped raw queue cannot finish work. Do not retain Busy as a
			// leaf, project wait_for_legacy_work, or publish a recovery alias.
			return recoveryfault.Migration("predecessor_pair_unavailable", protocol.ErrBinding)
		}
		return err
	}
	rechecked, err := ObservePrivateRestore(ctx, pin, published, resolution)
	if err != nil {
		return err
	}
	if rechecked.Presence() != PrivateRestorePresent || rechecked.Source() != restore.Source() {
		return recoveryfault.Migration("predecessor_pair_unavailable", protocol.ErrPrivateRestoreLayout)
	}
	observation, err := previous.availableForTransition(ctx, true)
	if err != nil {
		return err
	}
	return previous.requireStoppedPrivateCallback(observation)
}

func (c *Client) bindPrivateInstalledCallback(ctx context.Context) (*Client, error) {
	prepared, err := Bind(ctx, c.runtimeBinding.ClientExecutable, c.binding.ConfigPath, c.options)
	if err == nil {
		err = attachPrivateDaemon(prepared, c.runtimeBinding.DaemonExecutable)
	}
	if err != nil {
		return nil, errors.Join(err, prepared.CloseAfterPending(err))
	}
	return prepared, nil
}

func syncPreparedPrivateCallback(root, base string) error {
	if _, present, err := recoveryconfig.ReadBinding(root); err != nil {
		return err
	} else if present {
		return recordfile.Acknowledge(base)
	}
	return nil
}

func (c *Client) replacePrivateInstalledCallback(ctx context.Context, root string, expected, replacement []byte) error {
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	return guardPrivateGeneration(ctx, root, c.options.PrivateGenerationGuard, func() error {
		current, err := recordfile.Read(c.binding.ConfigPath, protocol.MaxControlBytes)
		if err != nil {
			return err
		}
		if !bytes.Equal(current, expected) {
			return fmt.Errorf("%w: private config changed during callback preparation", protocol.ErrBinding)
		}
		if _, present, err := migrationjournal.Read(base); err != nil || present {
			return prooferr.Classify(protocol.ErrPrivateSupervisorMigrationRequired, err)
		}
		return recordfile.Replace(base, c.binding.ConfigPath, ".private-config-", "private callback migration config", replacement, true)
	})
}
