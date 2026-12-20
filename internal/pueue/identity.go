package pueue

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationref"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// publishPrivateSupervisorBindingIfAbsentContext records a verified predecessor
// before migration can stop its daemon. It is intentionally create-once: a
// later generation may replace the logical binding only through the
// readiness-gated identity publication transaction.
func publishPrivateSupervisorBindingIfAbsentContext(ctx context.Context, stateRoot string, binding supervisorref.SupervisorRef, guard PrivateGenerationGuard) error {
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !supervisorroot.IsPrivateConfig(stateRoot, binding.ConfigPath) {
		return protocol.ErrConfiguration
	}
	if err := generationref.Validate(binding); err != nil {
		return err
	}
	if existing, found, err := bindingrecord.Read(stateRoot); err != nil {
		return err
	} else if found {
		if !supervisorref.SameSupervisorIdentity(existing, binding) {
			return fmt.Errorf("%w: private supervisor logical binding changed", protocol.ErrBinding)
		}
		return nil
	}
	data, err := controlrecord.MarshalCanonical(identityrecord.Binding{SchemaVersion: task.SchemaVersion, Binding: binding})
	if err != nil {
		return fmt.Errorf("%w: marshal private supervisor binding: %w", protocol.ErrConfiguration, err)
	}
	// Cancellation can revoke publication before staging. Once staging starts,
	// the canonical writer retains ownership through its barriers and cleanup.
	if err = ctx.Err(); err != nil {
		return err
	}
	return guardPrivateGeneration(ctx, stateRoot, guard, func() error {
		return recordfile.Publish(filepath.Join(stateRoot, privatepath.SupervisorDirectory), identityrecord.BindingPath(stateRoot), data)
	})
}

// EnsurePrivateSupervisorBindingWithLock adopts a live private daemon whose
// launch identity predates the separate logical binding record. The caller
// holds the root bootstrap lock. Existing identities are never replaced, and
// success requires the canonical private lifecycle to be complete.
func (c *Client) EnsurePrivateSupervisorBindingWithLock(ctx context.Context, stateRoot string) error {
	return c.ensurePrivateSupervisorBindingWithReady(ctx, stateRoot, c.Ready)
}

// ready is a scoped test seam for cancellation after a completed observation.
// Production always uses Ready and the same create-once publication owner.
func (c *Client) ensurePrivateSupervisorBindingWithReady(ctx context.Context, stateRoot string, ready func(context.Context) error) error {
	if err := c.validateBindingAdoption(ctx, stateRoot); err != nil {
		return err
	}
	if err := ready(ctx); err != nil {
		return privatePublishedRecoveryError(err)
	}
	identity, found, err := identityrecord.ReadDaemon(filepath.Join(stateRoot, privatepath.SupervisorDirectory))
	if err != nil {
		return privatePublishedRecoveryError(err)
	}
	if !found || !migration.MatchesBinding(identity, c.binding) {
		return fmt.Errorf("%w: private daemon identity does not match the live binding", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	published, found, err := bindingrecord.Read(stateRoot)
	if err != nil {
		return privatePublishedRecoveryError(err)
	}
	if found && !generationref.Matches(published, c.binding) {
		return fmt.Errorf("%w: private supervisor is not the published generation", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	if !found {
		// The binding is derived from the daemon identity read above, so that
		// record is proven before the binding becomes visible.
		if err = recordfile.Acknowledge(filepath.Join(stateRoot, privatepath.SupervisorDirectory)); err != nil {
			return err
		}
	}
	if err = publishPrivateSupervisorBindingIfAbsentContext(ctx, stateRoot, c.binding, c.options.PrivateGenerationGuard); err != nil {
		return privatePublishedRecoveryError(err)
	}
	// Binding publication has already run. Preserve the migration postcondition
	// error without claiming that this operation stopped before mutation.
	return ensurePrivateSupervisorMigrationComplete(stateRoot, c.binding, privateTransitionPostconditionError())
}

// validateBindingAdoption checks that this client may adopt its live daemon
// as the logical binding of stateRoot before anything is read.
func (c *Client) validateBindingAdoption(ctx context.Context, stateRoot string) error {
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if c == nil || !supervisorroot.IsPrivateConfig(stateRoot, c.binding.ConfigPath) {
		return protocol.ErrConfiguration
	}
	if !supervisorref.SameSupervisorIdentity(c.binding, c.runtimeBinding) {
		return protocol.ErrPrivateSupervisorMigrationRequired
	}
	return nil
}

func privateTransitionPostconditionError() error {
	return fmt.Errorf("%w: published private supervisor transition is incomplete", protocol.ErrPrivateSupervisorMigrationRequired)
}

func ensurePrivateSupervisorMigrationComplete(stateRoot string, binding supervisorref.SupervisorRef, incompleteErr error) error {
	// A missing caller-supplied failure must never authorize incomplete state.
	if incompleteErr == nil {
		return protocol.ErrBinding
	}
	complete, err := generationhistory.Complete(stateRoot, binding)
	if err != nil {
		return privatePublishedRecoveryError(err)
	}
	if !complete {
		return incompleteErr
	}
	return nil
}

// authorizePrivateMutationWithLock checks the published generation while the
// caller retains its bootstrap lease. Generation writers hold the EX lease, so
// a caller's SH lease keeps these facts stable for a read-only eligibility
// observation; only a check under the caller's EX lease authorizes mutation.
// A compatible recovery pair can control that generation without owning its
// persisted executable provenance. The mutation follows from the generation
// records read here, so they are acknowledged before it is authorized.
func (c *Client) authorizePrivateMutationWithLock(stateRoot string) error {
	published, found, err := bindingrecord.Read(stateRoot)
	if err != nil {
		return privatePublishedRecoveryError(err)
	}
	if !found {
		return protocol.ErrPrivateSupervisorMigrationRequired
	}
	if err = ensurePrivateSupervisorMigrationComplete(stateRoot, published, ErrPrivateSupervisorTransitionIncomplete); err != nil {
		return err
	}
	if !supervisorref.SameSupervisorIdentity(c.runtimeBinding, published) {
		return protocol.ErrBinding
	}
	return recordfile.Acknowledge(filepath.Join(stateRoot, privatepath.SupervisorDirectory))
}

func restorePrivateSupervisorBindingFromSaved(ctx context.Context, stateRoot string, binding supervisorref.SupervisorRef, guard PrivateGenerationGuard) error {
	if existing, found, err := bindingrecord.Read(stateRoot); err != nil {
		return err
	} else if found {
		if !supervisorref.SameSupervisorIdentity(existing, binding) {
			return fmt.Errorf("%w: private supervisor logical binding changed", protocol.ErrPrivateSupervisorMigrationRequired)
		}
		return nil
	}
	if _, found, err := identityrecord.ReadDaemon(filepath.Join(stateRoot, privatepath.SupervisorDirectory)); err != nil {
		return err
	} else if !found {
		return nil
	}
	// A saved task or inspection record is the validated logical owner of this
	// state-rooted config. Recreate only that missing logical record; daemon
	// provenance remains separate and is reconciled by the normal bootstrap.
	// Recreation follows from the daemon identity read above, so that record
	// is proven first.
	if err := recordfile.Acknowledge(filepath.Join(stateRoot, privatepath.SupervisorDirectory)); err != nil {
		return err
	}
	return publishPrivateSupervisorBindingIfAbsentContext(ctx, stateRoot, binding, guard)
}

// recoverPrivateIdentityPublication reports whether readiness-gated publication
// was replayed. Callers may not classify a later refusal as pre-mutation after
// a successful replay.
func recoverPrivateIdentityPublication(stateRoot string) (bool, error) {
	if !filepath.IsAbs(stateRoot) || filepath.Clean(stateRoot) != stateRoot {
		return false, protocol.ErrConfiguration
	}
	pending, found, err := identityrecord.ReadPublication(stateRoot)
	if err != nil || !found {
		return false, err
	}
	// Replay replaces the published binding from this body, so the body is
	// proven durable here rather than by the replacement's own staging order.
	if err = recordfile.Acknowledge(filepath.Join(stateRoot, privatepath.SupervisorDirectory)); err != nil {
		return false, err
	}
	if err = publishPrivateIdentityPublication(stateRoot, pending); err != nil {
		return false, err
	}
	return true, nil
}

func publishPrivateIdentityPublication(stateRoot string, pending identityrecord.Publication) error {
	if err := validatePrivateRestartPublication(stateRoot, pending.Binding); err != nil {
		return err
	}
	return publishPrivateIdentityPublicationValidated(stateRoot, pending)
}

// Only the canonical identity owner calls this after its ordinary or exact
// linked upgrade authorization. It performs no second generation commit.
func publishPrivateIdentityPublicationValidated(stateRoot string, pending identityrecord.Publication) error {
	pendingPath := identityrecord.PublicationPath(stateRoot)
	bindingData, err := controlrecord.MarshalCanonical(identityrecord.Binding{
		SchemaVersion: task.SchemaVersion,
		Binding:       pending.Binding,
	})
	if err != nil {
		return fmt.Errorf("%w: marshal private identity publication binding: %w", protocol.ErrConfiguration, err)
	}
	daemonData, err := controlrecord.MarshalCanonical(migration.ForBinding(pending.Binding))
	if err != nil {
		return fmt.Errorf("%w: marshal private identity publication daemon: %w", protocol.ErrConfiguration, err)
	}
	if err = replacePrivateSupervisorBindingRecord(stateRoot, bindingData); err != nil {
		return err
	}
	if err = replacePrivateDaemonIdentityRecord(filepath.Join(stateRoot, privatepath.SupervisorDirectory), daemonData); err != nil {
		return err
	}
	if err = os.Remove(pendingPath); err != nil && !prooferr.DecisionIs(err, os.ErrNotExist) {
		return fmt.Errorf("%w: clear private identity publication: %w", protocol.ErrConfiguration, err)
	}
	return recordfile.SyncDirectory(filepath.Join(stateRoot, privatepath.SupervisorDirectory))
}

func publishPrivateDaemonIdentity(base string, binding supervisorref.SupervisorRef) error {
	identity := migration.ForBinding(binding)
	if err := migration.CheckDaemonIdentity(identity); err != nil {
		return fmt.Errorf("%w: validate private supervisor identity: %w", protocol.ErrConfiguration, err)
	}
	if binding.ConfigPath == "" {
		return publishDaemonOnlyIdentity(base, identity)
	}
	if err := supervisorref.ValidateFreshSupervisorRef(binding); err != nil {
		return fmt.Errorf("%w: validate private supervisor binding: %w", protocol.ErrConfiguration, err)
	}
	stateRoot, private := supervisorroot.ForConfig(binding.ConfigPath)
	if !private {
		return publishDaemonOnlyIdentity(base, identity)
	}
	if err := validatePrivateRestartPublication(stateRoot, binding); err != nil {
		return err
	}
	data, err := controlrecord.MarshalCanonical(identity)
	if err != nil {
		return fmt.Errorf("%w: marshal private daemon identity: %w", protocol.ErrConfiguration, err)
	}
	if _, err = recoverPrivateIdentityPublication(stateRoot); err != nil {
		return err
	}
	bindingData, err := controlrecord.MarshalCanonical(identityrecord.Binding{SchemaVersion: task.SchemaVersion, Binding: binding})
	if err != nil {
		return fmt.Errorf("%w: marshal private supervisor binding: %w", protocol.ErrConfiguration, err)
	}
	pendingData, err := controlrecord.MarshalCanonical(identityrecord.Publication{
		SchemaVersion: task.SchemaVersion,
		Binding:       binding,
	})
	if err != nil {
		return fmt.Errorf("%w: marshal private identity publication: %w", protocol.ErrConfiguration, err)
	}
	if err = recordfile.Publish(filepath.Join(stateRoot, privatepath.SupervisorDirectory), identityrecord.PublicationPath(stateRoot), pendingData); err != nil {
		return err
	}
	if err = replacePrivateSupervisorBindingRecord(filepath.Dir(base), bindingData); err != nil {
		return err
	}
	if err = replacePrivateDaemonIdentityRecord(base, data); err != nil {
		return err
	}
	if err = os.Remove(identityrecord.PublicationPath(stateRoot)); err != nil && !prooferr.DecisionIs(err, os.ErrNotExist) {
		return fmt.Errorf("%w: clear private identity publication: %w", protocol.ErrConfiguration, err)
	}
	return recordfile.SyncDirectory(filepath.Join(stateRoot, privatepath.SupervisorDirectory))
}

func publishDaemonOnlyIdentity(base string, identity migration.DaemonIdentity) error {
	if err := migration.CheckDaemonIdentity(identity); err != nil {
		return fmt.Errorf("%w: validate private daemon identity: %w", protocol.ErrConfiguration, err)
	}
	data, err := controlrecord.MarshalCanonical(identity)
	if err != nil {
		return fmt.Errorf("%w: marshal private daemon identity: %w", protocol.ErrConfiguration, err)
	}
	return replacePrivateDaemonIdentityRecord(base, data)
}

func replacePrivateSupervisorBindingRecord(stateRoot string, data []byte) error {
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	destination := identityrecord.BindingPath(stateRoot)
	return recordfile.Replace(base, destination, ".private-binding-", "private supervisor binding", data, true)
}

// replacePrivateDaemonIdentityRecord atomically replaces launch provenance
// after the supervisor it describes has passed readiness. The create-once
// publisher below remains strict for all other private records.
func replacePrivateDaemonIdentityRecord(base string, data []byte) error {
	destination := identityrecord.DaemonPath(base)
	return recordfile.Replace(base, destination, recordfile.StagePrefix, "private daemon identity", data, false)
}
