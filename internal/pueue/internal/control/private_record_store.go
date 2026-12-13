package control

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func privateMigrationRecordPath(base string) string {
	return filepath.Join(base, privateMigrationRecordName)
}

func privateBootstrapRecordPath(stateRoot string) string {
	return filepath.Join(stateRoot, privateSupervisorDirectory, privateBootstrapRecordName)
}

// PrivateBootstrapPending reports bootstrap intent or an unfinished lifecycle
// fence. Pending alone never grants startup or configuration repair authority.
func PrivateBootstrapPending(stateRoot string) (bool, error) {
	record, found, err := readPrivateBootstrapRecord(stateRoot)
	return found && (record.RuntimeRestart == nil || runtimeRestartPending(record)), err
}

// Initial bootstrap/recovery permissions belong only to the legacy forms.
// Runtime intent is an admission fence, never configuration repair authority.
func privateLegacyBootstrapPending(stateRoot string) (bool, error) {
	record, found, err := readPrivateBootstrapRecord(stateRoot)
	return found && record.RuntimeRestart == nil && record.DrainV1 == nil, err
}

func readPrivateBootstrapRecord(stateRoot string) (privateBootstrapRecord, bool, error) {
	if !filepath.IsAbs(stateRoot) || filepath.Clean(stateRoot) != stateRoot {
		return privateBootstrapRecord{}, false, ErrConfiguration
	}
	data, err := readRegular(privateBootstrapRecordPath(stateRoot), MaxControlBytes)
	if errors.Is(err, os.ErrNotExist) {
		return privateBootstrapRecord{}, false, nil
	}
	if err != nil {
		return privateBootstrapRecord{}, false, err
	}
	var record privateBootstrapRecord
	if err = task.DecodeStrict(data, &record); err != nil {
		return privateBootstrapRecord{}, false, errors.Join(ErrBinding, err)
	}
	if record.SchemaVersion != task.SchemaVersion {
		return privateBootstrapRecord{}, false, fmt.Errorf("%w: unsupported private bootstrap journal schema %d", task.ErrUnsupportedSchema, record.SchemaVersion)
	}
	if err = validatePrivateBootstrapVariants(stateRoot, record); err != nil {
		return privateBootstrapRecord{}, false, err
	}
	return record, true, nil
}

func validatePrivateBootstrapVariants(stateRoot string, record privateBootstrapRecord) error {
	variants := 0
	if record.Restart != nil {
		variants++
	}
	if record.RuntimeRestart != nil {
		variants++
	}
	if record.DrainV1 != nil {
		variants++
	}
	if variants > 1 {
		return ErrBinding
	}
	if record.DrainV1 != nil {
		if err := validatePrivateUpgradeDrain(stateRoot, *record.DrainV1); err != nil {
			return err
		}
	}
	if record.Restart != nil {
		if err := validatePrivatePairRestartIntent(stateRoot, *record.Restart); err != nil {
			return err
		}
	}
	if record.RuntimeRestart != nil {
		if err := validatePrivateRuntimeRestartRecord(stateRoot, *record.RuntimeRestart); err != nil {
			return err
		}
	}
	return nil
}

// Called only inside an existing generation commit callback. A later genuine
// bootstrap may supersede a completed receipt, with actual EX retained; an
// unfinished runtime transition is never replaced by generic bootstrap.
func markPrivateBootstrapPendingWithinCommit(ctx context.Context, stateRoot string) error {
	record, _, err := readPrivateBootstrapRecord(stateRoot)
	if err != nil {
		return err
	}
	if record.DrainV1 != nil {
		return ErrPrivateUpgradePending
	}
	if record.RuntimeRestart == nil {
		return markPrivateBootstrapPending(stateRoot)
	}
	if runtimeRestartPending(record) {
		return ErrPrivateRuntimeRestartPending
	}
	if err = requireRuntimeRestartBootstrapEX(ctx, stateRoot); err != nil {
		return err
	}
	data, err := task.MarshalCanonical(privateBootstrapRecord{SchemaVersion: task.SchemaVersion})
	if err != nil {
		return err
	}
	return replacePrivateRecordAtomic(filepath.Join(stateRoot, privateSupervisorDirectory), privateBootstrapRecordPath(stateRoot),
		".private-bootstrap-", "private bootstrap journal", data, true)
}

func markPrivateBootstrapPending(stateRoot string) error {
	data, err := task.MarshalCanonical(privateBootstrapRecord{SchemaVersion: task.SchemaVersion})
	if err != nil {
		return fmt.Errorf("%w: marshal private bootstrap journal: %w", ErrConfiguration, err)
	}
	base := filepath.Join(stateRoot, privateSupervisorDirectory)
	return publishPrivateRecord(base, privateBootstrapRecordPath(stateRoot), data)
}

func clearPrivateBootstrapPending(stateRoot string) error {
	record, found, err := readPrivateBootstrapRecord(stateRoot)
	if err != nil || !found {
		return err
	}
	// Generic clear preserves runtime receipts and upgrade fences. Each
	// lifecycle owner alone settles its exact record.
	if record.RuntimeRestart != nil || record.DrainV1 != nil {
		return nil
	}
	if err = os.Remove(privateBootstrapRecordPath(stateRoot)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: remove private bootstrap journal: %w", ErrConfiguration, err)
	}
	return syncPrivateDirectory(filepath.Join(stateRoot, privateSupervisorDirectory))
}

func loadPrivateMigrationRecord(base string) (record privateMigrationRecord, found bool, resultErr error) {
	data, err := readRegular(privateMigrationRecordPath(base), MaxControlBytes)
	if errors.Is(err, os.ErrNotExist) {
		return privateMigrationRecord{}, false, nil
	}
	if err != nil {
		return privateMigrationRecord{}, false, errors.Join(ErrBinding, err)
	}
	record, invalid := migration.DecodeRecord(data)
	if invalid != nil {
		return privateMigrationRecord{}, false, privateMigrationDecodeError(invalid)
	}
	if err = validateLoadedPrivateUpgradeRecord(base, record); err != nil {
		return privateMigrationRecord{}, false, err
	}
	return record, true, nil
}

func validateLoadedPrivateUpgradeRecord(base string, record privateMigrationRecord) error {
	if record.UpgradeGeneration.OperationID != "" {
		u := record.UpgradeGeneration
		bootstrap, found, err := readPrivateBootstrapRecord(filepath.Dir(base))
		if err != nil || !found || bootstrap.DrainV1 == nil {
			return errors.Join(ErrBinding, err)
		}
		drain := *bootstrap.DrainV1
		if drain.OperationID != u.OperationID || drain.Root != u.Root || drain.Predecessor != u.Predecessor || drain.Mode != u.Mode ||
			drain.SelectedPair.ClientExecutable != u.Target.ClientExecutable || drain.SelectedPair.DaemonExecutable != u.Target.DaemonExecutable ||
			(drain.Phase != UpgradeAuthorized && drain.Phase != UpgradeMigrating) {
			return ErrBinding
		}
	}
	return nil
}

// publishPrivateMigrationState preserves progress when resuming a journal.
// Other publishers retain their create-once equality checks.
func publishPrivateMigrationState(base string, record privateMigrationRecord) error {
	data, err := marshalPrivateMigrationRecord(record)
	if err != nil {
		return err
	}
	return publishPrivateRecord(base, privateMigrationRecordPath(base), data)
}

func clearPrivateMigrationRecord(base string, expected privateMigrationRecord) error {
	record, found, err := loadPrivateMigrationRecord(base)
	if err != nil || !found {
		return err
	}
	if record != expected {
		return fmt.Errorf("%w: private migration journal changed", ErrBinding)
	}
	if err = os.Remove(privateMigrationRecordPath(base)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: remove private migration journal: %w", ErrConfiguration, err)
	}
	return syncPrivateDirectory(base)
}

func replacePrivateMigrationRecord(base string, expected, replacement privateMigrationRecord) error {
	if expected.Legacy != replacement.Legacy || expected.Successor != replacement.Successor {
		return fmt.Errorf("%w: accepted private migration identities are immutable", ErrPrivateSupervisorMigrationRequired)
	}
	if expected.LegacyShutdownAcknowledged && (!replacement.LegacyShutdownAcknowledged || expected.LegacyPID != replacement.LegacyPID || expected.LegacyProcessStart != replacement.LegacyProcessStart) {
		return fmt.Errorf("%w: acknowledged predecessor shutdown is immutable", ErrPrivateSupervisorMigrationRequired)
	}
	current, found, err := loadPrivateMigrationRecord(base)
	if err != nil {
		return err
	}
	if !found || current != expected {
		return fmt.Errorf("%w: private migration journal changed", ErrBinding)
	}
	data, err := marshalPrivateMigrationRecord(replacement)
	if err != nil {
		return err
	}
	return replacePrivateRecord(base, privateMigrationRecordPath(base), data)
}

// replacePreparedPrivateMigrationSuccessor changes only the reversible target.
// Phase updates continue through the immutable-identity writer above.
func replacePreparedPrivateMigrationSuccessor(base string, expected privateMigrationRecord, successor privateDaemonIdentity) error {
	if !privateMigrationRetargetable(expected) || successor == expected.Legacy || !privateLogicalIdentityPresent(successor) {
		return fmt.Errorf("%w: private migration cannot replace its accepted successor", ErrPrivateSupervisorMigrationRequired)
	}
	current, found, err := loadPrivateMigrationRecord(base)
	if err != nil {
		return err
	}
	if !found || current != expected {
		return fmt.Errorf("%w: private migration journal changed", ErrBinding)
	}
	replacement := expected
	replacement.Successor = successor
	data, err := marshalPrivateMigrationRecord(replacement)
	if err != nil {
		return err
	}
	return replacePrivateRecord(base, privateMigrationRecordPath(base), data)
}

func privateMigrationHistoryPath(base string) string {
	return filepath.Join(base, privateMigrationHistoryRecordName)
}

func loadPrivateMigrationHistory(base string) (history privateMigrationHistory, found bool, resultErr error) {
	data, err := readRegular(privateMigrationHistoryPath(base), MaxControlBytes)
	if errors.Is(err, os.ErrNotExist) {
		return privateMigrationHistory{}, false, nil
	}
	if err != nil {
		return privateMigrationHistory{}, false, errors.Join(ErrBinding, err)
	}
	history, invalid := migration.DecodeHistory(data)
	if invalid != nil {
		return privateMigrationHistory{}, false, privateMigrationHistoryDecodeError(invalid)
	}
	return history, true, nil
}

func appendPrivateMigrationHistory(base string, record privateMigrationRecord) error {
	if _, err := marshalPrivateMigrationRecord(record); err != nil {
		return err
	}
	if err := validatePrivateMigrationHistoryRecord(record); err != nil {
		return err
	}
	history, found, err := loadPrivateMigrationHistory(base)
	if err != nil {
		return err
	}
	if !found {
		history = privateMigrationHistory{SchemaVersion: task.SchemaVersion}
	}
	for _, existing := range history.Migrations {
		if existing == record {
			return nil
		}
	}
	history.Migrations = append(history.Migrations, record)
	data, invalid := migration.EncodeHistory(history)
	if invalid != nil {
		return privateMigrationHistoryEncodeError(invalid)
	}
	return replacePrivateRecord(base, privateMigrationHistoryPath(base), data)
}

func privateLogicalIdentityMatchesBinding(identity privateDaemonIdentity, binding task.SupervisorRef) bool {
	if !privateLogicalIdentityPresent(identity) {
		return false
	}
	current := privateDaemonIdentityForBinding(binding)
	return identity.ConfigPath == current.ConfigPath &&
		identity.ConfigDigest == current.ConfigDigest &&
		identity.ResolvedConfigSHA256 == current.ResolvedConfigSHA256 &&
		identity.Endpoint == current.Endpoint
}

// PrivateSupervisorGenerationMatches reports whether a task or inspection
// receipt belongs to the current private supervisor generation or a published
// predecessor retained in the migration history. Terminal queue rows remain
// auditable after a later logical migration without accepting another root's
// supervisor identity.
func PrivateSupervisorGenerationMatches(stateRoot string, binding task.SupervisorRef) (bool, error) {
	if !IsPrivateConfig(stateRoot, binding.ConfigPath) {
		return false, ErrConfiguration
	}
	if current, found, err := loadPrivateSupervisorBinding(stateRoot); err != nil {
		return false, err
	} else if found && task.SameSupervisorIdentity(current, binding) {
		return true, nil
	}
	history, found, err := loadPrivateMigrationHistory(filepath.Join(stateRoot, privateSupervisorDirectory))
	if err != nil || !found {
		return false, err
	}
	for _, migration := range history.Migrations {
		if privateLogicalIdentityMatchesBinding(migration.Legacy, binding) || privateLogicalIdentityMatchesBinding(migration.Successor, binding) {
			return true, nil
		}
	}
	return false, nil
}

func marshalPrivateMigrationRecord(record privateMigrationRecord) ([]byte, error) {
	data, invalid := migration.EncodeRecord(record)
	if invalid != nil {
		return nil, privateMigrationEncodeError(invalid)
	}
	return data, nil
}

func validatePrivateMigrationHistoryRecord(record privateMigrationRecord) error {
	return privateMigrationHistoryDecodeError(migration.ValidateHistoryRecord(record))
}

func privateMigrationProcess(record privateMigrationRecord) (privateProcessIdentity, error) {
	if record.LegacyPID <= 0 || record.LegacyProcessStart == "" {
		return privateProcessIdentity{}, fmt.Errorf("%w: private migration journal lacks a predecessor process identity", ErrPrivateSupervisorMigrationRequired)
	}
	return privateProcessIdentity{PID: record.LegacyPID, StartToken: record.LegacyProcessStart}, nil
}

func replacePrivateRecord(base, destination string, data []byte) error {
	return replacePrivateRecordAtomic(base, destination, ".private-migration-", "private migration journal", data, false)
}

// replacePrivateRecordAtomic stages one existing private record and atomically
// replaces it. The caller supplies the stage prefix and record context so the
// error identifies the record being changed. Binding publication requests a
// directory barrier before rename as well as the common barrier afterward.
func replacePrivateRecordAtomic(base, destination, stagePrefix, recordContext string, data []byte, syncBeforeRename bool) (resultErr error) {
	file, stagePath, err := createPrivateStage(base, stagePrefix)
	if err != nil {
		return fmt.Errorf("%w: stage %s replacement: %w", ErrConfiguration, recordContext, err)
	}
	defer func() {
		if stagePath != "" {
			resultErr = errors.Join(resultErr, os.Remove(stagePath))
		}
	}()
	written, writeErr := file.Write(data)
	if writeErr != nil || written != len(data) {
		if writeErr == nil {
			writeErr = io.ErrShortWrite
		}
		return errors.Join(fmt.Errorf("%w: write %s: %w", ErrConfiguration, recordContext, writeErr), file.Close())
	}
	if err = privateBarrierFile(file); err != nil {
		return errors.Join(fmt.Errorf("%w: sync %s: %w", ErrConfiguration, recordContext, err), file.Close())
	}
	if err = file.Close(); err != nil {
		return fmt.Errorf("%w: close %s: %w", ErrConfiguration, recordContext, err)
	}
	if syncBeforeRename {
		if err = syncPrivateDirectory(base); err != nil {
			return fmt.Errorf("%w: sync %s directory before replacement: %w", ErrConfiguration, recordContext, err)
		}
	}
	if err = os.Rename(stagePath, destination); err != nil {
		return fmt.Errorf("%w: atomically replace %s: %w", ErrConfiguration, recordContext, err)
	}
	stagePath = ""
	if err = syncPrivateDirectory(base); err != nil {
		return fmt.Errorf("%w: sync %s directory after replacement: %w", ErrConfiguration, recordContext, err)
	}
	return nil
}

func privateDaemonIdentityPath(base string) string {
	return filepath.Join(base, "daemon.identity.json")
}

// recoverPrivateIdentityPublication reports whether readiness-gated publication
// was replayed. Callers may not classify a later refusal as pre-mutation after
// a successful replay.
func recoverPrivateIdentityPublication(stateRoot string) (bool, error) {
	if !filepath.IsAbs(stateRoot) || filepath.Clean(stateRoot) != stateRoot {
		return false, ErrConfiguration
	}
	pending, found, err := readPrivateIdentityPublication(stateRoot)
	if err != nil || !found {
		return false, err
	}
	if err = publishPrivateIdentityPublication(stateRoot, pending); err != nil {
		return false, err
	}
	return true, nil
}

func readPrivateIdentityPublication(stateRoot string) (privateIdentityPublicationRecord, bool, error) {
	var pending privateIdentityPublicationRecord
	pendingPath := privateIdentityPublicationPath(stateRoot)
	data, err := readRegular(pendingPath, MaxControlBytes)
	if errors.Is(err, os.ErrNotExist) {
		return pending, false, nil
	}
	if err != nil {
		return pending, false, fmt.Errorf("%w: read private identity publication: %w", ErrBinding, err)
	}
	if err = task.DecodeStrict(data, &pending); err != nil {
		return pending, false, fmt.Errorf("%w: decode private identity publication: %w", ErrBinding, err)
	}
	if pending.SchemaVersion != task.SchemaVersion {
		return pending, false, fmt.Errorf("%w: unsupported private identity publication schema %d", task.ErrUnsupportedSchema, pending.SchemaVersion)
	}
	if !IsPrivateConfig(stateRoot, pending.Binding.ConfigPath) {
		return pending, false, fmt.Errorf("%w: private identity publication is outside its state root", ErrBinding)
	}
	if err = validatePrivateSupervisorRef(pending.Binding); err != nil {
		return pending, false, fmt.Errorf("%w: validate private identity publication: %w", ErrBinding, err)
	}
	identity := privateDaemonIdentityForBinding(pending.Binding)
	if err = validatePrivateDaemonIdentity(identity); err != nil {
		return pending, false, fmt.Errorf("%w: validate private identity publication daemon: %w", ErrBinding, err)
	}
	return pending, true, nil
}

func publishPrivateIdentityPublication(stateRoot string, pending privateIdentityPublicationRecord) error {
	if err := validatePrivateRestartPublication(stateRoot, pending.Binding); err != nil {
		return err
	}
	return publishPrivateIdentityPublicationValidated(stateRoot, pending)
}

// Only the canonical identity owner calls this after its ordinary or exact
// linked upgrade authorization. It performs no second generation commit.
func publishPrivateIdentityPublicationValidated(stateRoot string, pending privateIdentityPublicationRecord) error {
	pendingPath := privateIdentityPublicationPath(stateRoot)
	bindingData, err := task.MarshalCanonical(privateSupervisorBindingRecord{
		SchemaVersion: task.SchemaVersion,
		Binding:       pending.Binding,
	})
	if err != nil {
		return fmt.Errorf("%w: marshal private identity publication binding: %w", ErrConfiguration, err)
	}
	daemonData, err := task.MarshalCanonical(privateDaemonIdentityForBinding(pending.Binding))
	if err != nil {
		return fmt.Errorf("%w: marshal private identity publication daemon: %w", ErrConfiguration, err)
	}
	if err = replacePrivateSupervisorBindingRecord(stateRoot, bindingData); err != nil {
		return err
	}
	if err = replacePrivateDaemonIdentityRecord(filepath.Join(stateRoot, privateSupervisorDirectory), daemonData); err != nil {
		return err
	}
	if err = os.Remove(pendingPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: clear private identity publication: %w", ErrConfiguration, err)
	}
	return syncPrivateDirectory(filepath.Join(stateRoot, privateSupervisorDirectory))
}

func publishPrivateDaemonIdentity(base string, binding task.SupervisorRef) error {
	identity := privateDaemonIdentityForBinding(binding)
	if err := validatePrivateDaemonIdentity(identity); err != nil {
		return fmt.Errorf("%w: validate private supervisor identity: %w", ErrConfiguration, err)
	}
	if binding.ConfigPath == "" {
		return publishDaemonOnlyIdentity(base, identity)
	}
	if err := task.ValidateFreshSupervisorRef(binding); err != nil {
		return fmt.Errorf("%w: validate private supervisor binding: %w", ErrConfiguration, err)
	}
	stateRoot, private := privateStateRoot(binding.ConfigPath)
	if !private {
		return publishDaemonOnlyIdentity(base, identity)
	}
	if err := validatePrivateRestartPublication(stateRoot, binding); err != nil {
		return err
	}
	data, err := task.MarshalCanonical(identity)
	if err != nil {
		return fmt.Errorf("%w: marshal private daemon identity: %w", ErrConfiguration, err)
	}
	if _, err = recoverPrivateIdentityPublication(stateRoot); err != nil {
		return err
	}
	bindingData, err := task.MarshalCanonical(privateSupervisorBindingRecord{SchemaVersion: task.SchemaVersion, Binding: binding})
	if err != nil {
		return fmt.Errorf("%w: marshal private supervisor binding: %w", ErrConfiguration, err)
	}
	pendingData, err := task.MarshalCanonical(privateIdentityPublicationRecord{
		SchemaVersion: task.SchemaVersion,
		Binding:       binding,
	})
	if err != nil {
		return fmt.Errorf("%w: marshal private identity publication: %w", ErrConfiguration, err)
	}
	if err = publishPrivateRecord(filepath.Join(stateRoot, privateSupervisorDirectory), privateIdentityPublicationPath(stateRoot), pendingData); err != nil {
		return err
	}
	if err = replacePrivateSupervisorBindingRecord(filepath.Dir(base), bindingData); err != nil {
		return err
	}
	if err = replacePrivateDaemonIdentityRecord(base, data); err != nil {
		return err
	}
	if err = os.Remove(privateIdentityPublicationPath(stateRoot)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: clear private identity publication: %w", ErrConfiguration, err)
	}
	return syncPrivateDirectory(filepath.Join(stateRoot, privateSupervisorDirectory))
}

func publishDaemonOnlyIdentity(base string, identity privateDaemonIdentity) error {
	if err := validatePrivateDaemonIdentity(identity); err != nil {
		return fmt.Errorf("%w: validate private daemon identity: %w", ErrConfiguration, err)
	}
	data, err := task.MarshalCanonical(identity)
	if err != nil {
		return fmt.Errorf("%w: marshal private daemon identity: %w", ErrConfiguration, err)
	}
	return replacePrivateDaemonIdentityRecord(base, data)
}

func replacePrivateSupervisorBindingRecord(stateRoot string, data []byte) error {
	base := filepath.Join(stateRoot, privateSupervisorDirectory)
	destination := privateSupervisorBindingPath(stateRoot)
	return replacePrivateRecordAtomic(base, destination, ".private-binding-", "private supervisor binding", data, true)
}

// replacePrivateDaemonIdentityRecord atomically replaces launch provenance
// after the supervisor it describes has passed readiness. The create-once
// publisher below remains strict for all other private records.
func replacePrivateDaemonIdentityRecord(base string, data []byte) error {
	destination := privateDaemonIdentityPath(base)
	return replacePrivateRecordAtomic(base, destination, privateRecordStagePrefix, "private daemon identity", data, false)
}

func publishPrivateRecord(base, destination string, data []byte) (resultErr error) {
	file, stagePath, err := createPrivateStage(base, privateRecordStagePrefix)
	if err != nil {
		return err
	}
	defer func() {
		if stagePath != "" {
			resultErr = errors.Join(resultErr, os.Remove(stagePath))
		}
	}()
	written, writeErr := file.Write(data)
	if writeErr != nil || written != len(data) {
		if writeErr == nil {
			writeErr = io.ErrShortWrite
		}
		return errors.Join(fmt.Errorf("%w: write private record: %w", ErrConfiguration, writeErr), file.Close())
	}
	if err = privateBarrierFile(file); err != nil {
		return errors.Join(fmt.Errorf("%w: sync private record: %w", ErrConfiguration, err), file.Close())
	}
	if err = file.Close(); err != nil {
		return fmt.Errorf("%w: close private record: %w", ErrConfiguration, err)
	}
	if err = os.Link(stagePath, destination); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%w: publish private record: %w", ErrConfiguration, err)
		}
		// Every EEXIST loser removes its own stage and barriers the directory,
		// which also repairs a winner whose publisher stopped before its
		// barrier; only then is the winner compared.
		cleanupErr := commitPrivateStage(base, &stagePath, "losing private record stage")
		existing, readErr := readRegular(destination, MaxControlBytes)
		if readErr != nil {
			return errors.Join(ErrBinding, readErr, cleanupErr)
		}
		if !bytes.Equal(existing, data) {
			return errors.Join(ErrBinding, cleanupErr)
		}
		return cleanupErr
	}
	return commitPrivateStage(base, &stagePath, "private record stage")
}

// commitPrivateStage unlinks only this attempt's stage, then one directory
// barrier makes the stage removal and any linked destination durable together.
// It completes a linked create-once publication and an EEXIST loser alike. The
// caller's deferred removal is disarmed first, so the stage is never unlinked
// twice; the barrier is attempted even when the unlink fails.
func commitPrivateStage(base string, stagePath *string, stageContext string) error {
	stage := *stagePath
	*stagePath = ""
	var removeErr error
	if err := os.Remove(stage); err != nil {
		removeErr = fmt.Errorf("%w: remove %s: %w", ErrConfiguration, stageContext, err)
	}
	return errors.Join(syncPrivateDirectory(base), removeErr)
}
