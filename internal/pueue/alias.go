package pueue

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/configpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfacts"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationphase"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationref"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoveryconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	protocolconfig "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/config"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// PersistPrivateRecoveryBinding makes the currently used legacy config
// reusable by queued workers. The caller must hold the state-root bootstrap
// lock and must have already proven that the endpoint owns active work.
func (c *Client) PersistPrivateRecoveryBinding(stateRoot string) error {
	return c.PersistPrivateRecoveryBindingContext(context.Background(), stateRoot)
}

// PersistPrivateRecoveryBindingContext retains the caller's publication deadline.
func (c *Client) PersistPrivateRecoveryBindingContext(ctx context.Context, stateRoot string) error {
	if c == nil {
		return protocol.ErrConfiguration
	}
	if !filepath.IsAbs(stateRoot) || filepath.Clean(stateRoot) != stateRoot || !supervisorroot.IsPrivateConfig(stateRoot, c.binding.ConfigPath) {
		return protocol.ErrConfiguration
	}
	if err := generationref.ValidateSaved(c.binding); err != nil {
		return prooferr.Classify(protocol.ErrBinding, fmt.Errorf("preserve legacy supervisor binding: %w", err))
	}
	if err := recoverPrivateRecoveryPublication(stateRoot); err != nil {
		return err
	}
	existing, found, err := recoveryconfig.ReadBinding(stateRoot)
	if err != nil {
		return err
	}
	if found {
		if !supervisorref.SameSupervisorIdentity(existing.Supervisor, c.binding) {
			return fmt.Errorf("%w: another legacy supervisor recovery binding is active", protocol.ErrBinding)
		}
		return nil
	}
	data, err := recordfile.Read(c.runtimeBinding.ConfigPath, protocol.MaxControlBytes)
	if err != nil {
		return prooferr.Classify(protocol.ErrBinding, fmt.Errorf("read legacy recovery config: %w", err))
	}
	return guardPrivateGeneration(ctx, stateRoot, c.options.PrivateGenerationGuard, func() error {
		return c.persistPrivateRecoveryData(stateRoot, data)
	})
}

func (c *Client) persistPrivateRecoveryData(stateRoot string, data []byte) error {
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	options, err := optionsForSavedBinding(c.binding, c.options)
	if err != nil {
		return err
	}
	resolution, err := privateResolution(options)
	if err != nil {
		return err
	}
	config, err := protocolconfig.ParseConfig(data)
	if err != nil {
		return err
	}
	resolved, err := configpath.Resolve(config, resolution)
	if err != nil {
		return err
	}
	if err = migrationconfig.Validate(resolved, base, c.binding.Endpoint); err != nil {
		return err
	}
	configPath := recoverybinding.ConfigPath(stateRoot)
	record := recoverybinding.Record{
		SchemaVersion: task.SchemaVersion,
		Supervisor:    c.binding,
		ConfigPath:    configPath,
		ConfigSHA256:  taskdigest.ComputeSHA256(data),
	}
	pendingData, err := controlrecord.MarshalCanonical(recoverybinding.Publication{
		SchemaVersion: task.SchemaVersion,
		Binding:       record,
	})
	if err != nil {
		return fmt.Errorf("%w: marshal legacy recovery publication: %w", protocol.ErrConfiguration, err)
	}
	if err = recordfile.Publish(base, recoverybinding.PendingConfigPath(stateRoot), data); err != nil {
		return err
	}
	if err = recordfile.Publish(base, recoverybinding.PendingRecordPath(stateRoot), pendingData); err != nil {
		return err
	}
	// Both create-once commits proved these exact bytes under the same
	// bootstrap lock. Only an interrupted publication needs a replay proof.
	return publishPrivateRecoveryPublication(stateRoot, record, data)
}

// Only same-generation explicit migration supplies authorizeQuiescent. The
// callback is used for a validated self-alias without completed history and
// runs under the caller's existing EX lease before the canonical removal.
func retirePrivateRecoveryBinding(ctx context.Context, stateRoot string, successor supervisorref.SupervisorRef, authorizeQuiescent func(context.Context) error, guard PrivateGenerationGuard) error {
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := generationref.ValidateSaved(successor); err != nil {
		return err
	}
	if err := recoverPrivateRecoveryPublication(stateRoot); err != nil {
		return err
	}
	record, found, err := recoverybinding.Read(stateRoot)
	if err != nil {
		return err
	}
	if !found {
		artifacts, artifactErr := recoveryconfig.ArtifactsPresent(stateRoot)
		if artifactErr != nil {
			return artifactErr
		}
		if !artifacts {
			return nil
		}
		if err = authorizePrivateRecoveryAliasRetirement(ctx, stateRoot, successor, nil, authorizeQuiescent); err != nil {
			return err
		}
		return guardPrivateGeneration(ctx, stateRoot, guard, func() error {
			return clearPrivateRecoveryBindingAuthorized(stateRoot, nil, true)
		})
	}
	if _, statErr := os.Stat(record.ConfigPath); statErr == nil {
		if _, err = recoveryconfig.EffectiveDigest(stateRoot, record); err != nil {
			return err
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return prooferr.Classify(protocol.ErrBinding, fmt.Errorf("inspect legacy recovery binding: %w", statErr))
	}
	if err = authorizePrivateRecoveryAliasRetirement(ctx, stateRoot, successor, &record, authorizeQuiescent); err != nil {
		return err
	}
	return guardPrivateGeneration(ctx, stateRoot, guard, func() error {
		return clearPrivateRecoveryBindingAuthorized(stateRoot, &record.Supervisor, false)
	})
}

func authorizePrivateRecoveryAliasRetirement(ctx context.Context, stateRoot string, successor supervisorref.SupervisorRef, record *recoverybinding.Record, authorizeQuiescent func(context.Context) error) error {
	facts, err := generationfacts.Load(stateRoot)
	if err != nil {
		return err
	}
	return authorizeObservedPrivateRecoveryAliasRetirement(ctx, stateRoot, successor, record, authorizeQuiescent, facts)
}

// The alias owner keeps one retirement policy. A purpose-specific caller may
// supply only its validated observation; ordinary retirement loads facts above.
func authorizeObservedPrivateRecoveryAliasRetirement(ctx context.Context, stateRoot string, successor supervisorref.SupervisorRef, record *recoverybinding.Record, authorizeQuiescent func(context.Context) error, facts generationphase.Facts) error {
	if facts.PublishedErr != nil {
		return facts.PublishedErr
	}
	current := facts.Published
	if !facts.PublishedFound || !generationref.Matches(current, successor) {
		return prooferr.Classify(
			protocol.ErrBinding,
			fmt.Errorf("%w: recovery alias successor is not the completed private generation", protocol.ErrPrivateSupervisorMigrationRequired),
		)
	}
	complete, err := facts.Complete(current, true)
	if err != nil {
		return err
	}
	if !complete {
		return prooferr.Classify(
			protocol.ErrBinding,
			fmt.Errorf("%w: completed private generation is not ready to retire its recovery alias", protocol.ErrPrivateSupervisorMigrationRequired),
		)
	}
	historical, historyErr := privateRecoveryAliasHistoryAuthorized(ctx, stateRoot, current, record)
	if historyErr != nil {
		return historyErr
	}
	if historical {
		return nil
	}
	if authorizeQuiescent != nil && record != nil {
		phase, phaseErr := facts.Phase(current)
		if phaseErr != nil {
			return phaseErr
		}
		if facts.AliasPresent && phase >= generationphase.Observable {
			return authorizeQuiescent(ctx)
		}
	}
	return privateRecoveryAliasHistoryRefusal(record)
}

func privateRecoveryAliasHistoryAuthorized(ctx context.Context, stateRoot string, current supervisorref.SupervisorRef, record *recoverybinding.Record) (bool, error) {
	if record != nil {
		return migrationhistory.Connected(ctx, stateRoot, record.Supervisor, current)
	}
	return migrationhistory.ContainsSuccessor(ctx, stateRoot, current)
}

func privateRecoveryAliasHistoryRefusal(record *recoverybinding.Record) error {
	if record != nil {
		return prooferr.Classify(
			protocol.ErrBinding,
			fmt.Errorf("%w: recovery alias predecessor is not connected to the completed successor", protocol.ErrPrivateSupervisorMigrationRequired),
		)
	}
	return prooferr.Classify(
		protocol.ErrBinding,
		fmt.Errorf("%w: orphaned recovery alias has no completed successor history", protocol.ErrPrivateSupervisorMigrationRequired),
	)
}

func clearPrivateRecoveryBindingContext(ctx context.Context, stateRoot string, expected supervisorref.SupervisorRef, guard PrivateGenerationGuard) error {
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := recoverPrivateRecoveryPublication(stateRoot); err != nil {
		return err
	}
	_, found, err := recoverybinding.Read(stateRoot)
	if err != nil {
		return err
	}
	if !found {
		// An absent alias is an idempotent read. Orphaned artifacts retain the
		// canonical refusal and cannot acquire removal authority from absence.
		return clearPrivateRecoveryAliasWithoutRecord(stateRoot, false)
	}
	return guardPrivateGeneration(ctx, stateRoot, guard, func() error {
		return clearPrivateRecoveryBindingAuthorized(stateRoot, &expected, false)
	})
}

func clearPrivateRecoveryBindingAuthorized(stateRoot string, expected *supervisorref.SupervisorRef, allowOrphan bool) error {
	if err := recoverPrivateRecoveryPublication(stateRoot); err != nil {
		return err
	}
	record, found, err := recoverybinding.Read(stateRoot)
	if err != nil {
		return err
	}
	if !found {
		return clearPrivateRecoveryAliasWithoutRecord(stateRoot, allowOrphan)
	}
	if expected != nil && !supervisorref.SameSupervisorIdentity(record.Supervisor, *expected) {
		return fmt.Errorf("%w: legacy recovery binding identity changed", protocol.ErrBinding)
	}
	return removePrivateRecoveryBindingFiles(stateRoot, record)
}

func clearPrivateRecoveryAliasWithoutRecord(stateRoot string, allowOrphan bool) error {
	artifacts, err := recoveryconfig.ArtifactsPresent(stateRoot)
	if err != nil {
		return err
	}
	if !artifacts {
		return nil
	}
	if !allowOrphan {
		return fmt.Errorf("%w: legacy recovery alias authority is unavailable", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	for _, path := range []string{recoverybinding.ConfigPath(stateRoot), recoverybinding.PendingConfigPath(stateRoot), recoverybinding.PendingRecordPath(stateRoot)} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: remove orphaned legacy recovery file: %w", protocol.ErrConfiguration, err)
		}
	}
	return recordfile.SyncDirectory(filepath.Join(stateRoot, privatepath.SupervisorDirectory))
}

func removePrivateRecoveryBindingFiles(stateRoot string, record recoverybinding.Record) error {
	for _, path := range []string{recoverybinding.RecordPath(stateRoot), record.ConfigPath, recoverybinding.PendingConfigPath(stateRoot), recoverybinding.PendingRecordPath(stateRoot)} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: remove legacy recovery binding: %w", protocol.ErrConfiguration, err)
		}
	}
	return recordfile.SyncDirectory(filepath.Join(stateRoot, privatepath.SupervisorDirectory))
}

func recoverPrivateRecoveryPublication(stateRoot string) error {
	pendingData, err := recordfile.Read(recoverybinding.PendingRecordPath(stateRoot), protocol.MaxControlBytes)
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		return removePrivateRecoveryStage(stateRoot)
	}
	if err != nil {
		return prooferr.Classify(protocol.ErrBinding, fmt.Errorf("read legacy recovery publication: %w", err))
	}
	record, err := recoverybinding.DecodePublication(stateRoot, pendingData)
	if err != nil {
		return err
	}
	// A crash may leave a visible final pair before its directory barrier.
	// Prove that exact pair before reporting a conflict or removing the
	// journal. Its staged config need no longer exist.
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if final, found, finalErr := recoveryconfig.ReadBinding(stateRoot); finalErr != nil {
		return finalErr
	} else if found {
		if err = recordfile.Acknowledge(base); err != nil {
			return err
		}
		if final != record {
			return fmt.Errorf("%w: final legacy recovery binding differs from pending publication", protocol.ErrBinding)
		}
		return removePrivateRecoveryStage(stateRoot)
	}
	data, err := recordfile.Read(recoverybinding.PendingConfigPath(stateRoot), protocol.MaxControlBytes)
	if err != nil {
		return prooferr.Classify(protocol.ErrBinding, fmt.Errorf("read staged legacy recovery config: %w", err))
	}
	if _, err = recoveryconfig.Digest(record, data); err != nil {
		return fmt.Errorf("validate staged legacy recovery config: %w", err)
	}
	if err = recordfile.Acknowledge(base); err != nil {
		return err
	}
	return publishPrivateRecoveryPublication(stateRoot, record, data)
}

// Unlink the journal before its config. One barrier covers every removal
// made here, even if removing the second file fails. No files means no sync.
func removePrivateRecoveryStage(stateRoot string) error {
	changed := false
	var removeErr error
	for _, path := range []string{recoverybinding.PendingRecordPath(stateRoot), recoverybinding.PendingConfigPath(stateRoot)} {
		if err := os.Remove(path); err == nil {
			changed = true
		} else if !errors.Is(err, os.ErrNotExist) {
			removeErr = fmt.Errorf("%w: remove incomplete legacy recovery stage: %w", protocol.ErrConfiguration, err)
			break
		}
	}
	if !changed {
		return removeErr
	}
	return prooferr.JoinOutcome(removeErr, recordfile.Acknowledge(filepath.Join(stateRoot, privatepath.SupervisorDirectory)))
}

func publishPrivateRecoveryPublication(stateRoot string, record recoverybinding.Record, data []byte) error {
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if err := recordfile.Publish(base, record.ConfigPath, data); err != nil {
		return err
	}
	if _, err := recoveryconfig.EffectiveDigest(stateRoot, record); err != nil {
		return err
	}
	finalData, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		return fmt.Errorf("%w: marshal legacy recovery binding: %w", protocol.ErrConfiguration, err)
	}
	if err = recordfile.Publish(base, recoverybinding.RecordPath(stateRoot), finalData); err != nil {
		return err
	}
	return removePrivateRecoveryStage(stateRoot)
}

func recoverPrivateRecoveryBinding(ctx context.Context, stateRoot string, saved supervisorref.SupervisorRef, clientExecutable, daemonExecutable string, options Options) (*Client, bool, bool, error) {
	if err := recoverPrivateRecoveryPublication(stateRoot); err != nil {
		return nil, false, false, err
	}
	record, found, err := recoveryconfig.ReadBinding(stateRoot)
	if err != nil || !found {
		return nil, false, found, err
	}
	if !supervisorref.SameSupervisorIdentity(record.Supervisor, saved) {
		return nil, false, true, fmt.Errorf("%w: another legacy supervisor recovery binding is active", protocol.ErrBinding)
	}
	options, err = optionsForSavedBinding(saved, options)
	if err != nil {
		return nil, false, true, err
	}
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	pending, pendingFound, err := migrationjournal.Read(base)
	if err != nil {
		return nil, false, true, prooferr.Classify(protocol.ErrPrivateSupervisorMigrationRequired, fmt.Errorf("read dispatched private migration journal: %w", err))
	}
	if pendingFound && pending.LegacyShutdownDispatched {
		return recoverDispatchedPrivateRecovery(ctx, base, record.Supervisor, pending, options)
	}
	if pendingFound && pending.LegacyShutdownRequested {
		return nil, false, true, fmt.Errorf("%w: predecessor shutdown is requested; resume private migration", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	return bindPrivateRecoveryClient(ctx, stateRoot, record, saved, clientExecutable, daemonExecutable, options)
}

func bindPrivateRecoveryTransport(ctx context.Context, record recoverybinding.Record, saved supervisorref.SupervisorRef, clientExecutable, daemonExecutable string, options Options) (*Client, error) {
	client, err := Bind(ctx, clientExecutable, record.ConfigPath, options)
	if err != nil {
		return nil, errors.Join(err, client.CloseAfterPending(err))
	}
	if client.Binding().Endpoint != saved.Endpoint {
		return nil, prooferr.Classify(protocol.ErrBinding, client.Close())
	}
	if err = attachPrivateDaemon(client, daemonExecutable); err != nil {
		return nil, errors.Join(err, client.Close())
	}
	client.binding = saved
	return client, nil
}

func bindPrivateRecoveryClient(ctx context.Context, operationRoot string, record recoverybinding.Record, saved supervisorref.SupervisorRef, clientExecutable, daemonExecutable string, options Options) (*Client, bool, bool, error) {
	client, err := bindPrivateRecoveryTransport(ctx, record, saved, clientExecutable, daemonExecutable, options)
	if err != nil {
		return nil, false, true, err
	}
	if constructionErr := recordPrivateClientConstruction(client, operationRoot); constructionErr != nil {
		return nil, false, true, errors.Join(constructionErr, client.CloseAfterPending(constructionErr))
	}
	observation, err := client.availableForTransition(ctx, true)
	if err == nil && !observation.ready() {
		err = client.validatePrivateGenerationLaunch(operationRoot)
	}
	if err == nil {
		err = client.closeRefusedPrivateEndpoint(ctx, observation)
	}
	if err != nil {
		return nil, false, true, errors.Join(err, client.CloseAfterPending(err))
	}
	if observation.ready() {
		return client, false, true, nil
	}
	if err = startDaemon(ctx, operationRoot, client.runtimeBinding.DaemonExecutable, client.runtimeBinding.ConfigPath, filepath.Dir(client.runtimeBinding.ConfigPath), options); err != nil {
		return nil, false, true, errors.Join(err, client.Close())
	}
	if err = waitReady(ctx, client, options.ObservationTimeout); err != nil {
		// Readiness failure is inconclusive, so do not stop a recovery-owned
		// endpoint before a successful liveness observation proves it is safe.
		combinedErr := err
		return nil, true, true, errors.Join(combinedErr, client.CloseAfterPending(combinedErr))
	}
	return client, true, true, nil
}

func recoverDispatchedPrivateRecovery(ctx context.Context, base string, binding supervisorref.SupervisorRef, pending migration.Record, options Options) (*Client, bool, bool, error) {
	if !migration.MatchesBinding(pending.Legacy, binding) {
		return nil, false, true, fmt.Errorf("%w: dispatched private migration journal does not match the recovery binding", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	if _, err := observeDispatchedPrivateMigrationShutdown(ctx, base, binding, pending, options); err != nil {
		return nil, false, true, err
	}
	return nil, false, true, fmt.Errorf("%w: dispatched predecessor shutdown is recorded; resume private migration", protocol.ErrPrivateSupervisorMigrationRequired)
}

// RetirePrivateRecoveryBindingWithOptionsContext separates quiescence and
// history authorization from the resident-guarded canonical retirement write.
func RetirePrivateRecoveryBindingWithOptionsContext(ctx context.Context, stateRoot string, successor supervisorref.SupervisorRef, options Options) error {
	return retirePrivateRecoveryBinding(ctx, stateRoot, successor, nil, options.PrivateGenerationGuard)
}

// ClearPrivateRecoveryBindingWithLock removes only the expected recovery alias.
// The caller proves historical authorization under the same bootstrap EX lease;
// the resident grant encloses the final identity comparison and removal.
func (c *Client) ClearPrivateRecoveryBindingWithLock(ctx context.Context, stateRoot string, saved supervisorref.SupervisorRef) error {
	if c == nil {
		return protocol.ErrConfiguration
	}
	return clearPrivateRecoveryBindingContext(ctx, stateRoot, saved, c.options.PrivateGenerationGuard)
}

// RetirePrivateRecoveryBindingContext uses this client's resident authority for
// the final write after canonical completed-generation/history authorization.
func (c *Client) RetirePrivateRecoveryBindingContext(ctx context.Context, stateRoot string, successor supervisorref.SupervisorRef) error {
	if c == nil {
		return protocol.ErrConfiguration
	}
	return retirePrivateRecoveryBinding(ctx, stateRoot, successor, nil, c.options.PrivateGenerationGuard)
}
