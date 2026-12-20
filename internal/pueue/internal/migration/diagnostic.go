package migration

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func DaemonIdentityError(invalid *ViolationError) error {
	if invalid == nil {
		return nil
	}
	switch invalid.Code {
	case ViolationExecutableDigest, ViolationConfigDigest, ViolationResolvedDigest:
		return invalid.Cause
	case ViolationEndpointScheme:
		return fmt.Errorf("%w: private supervisor endpoint is not a Unix socket", protocol.ErrBinding)
	case ViolationEndpointPath:
		return fmt.Errorf("%w: private supervisor endpoint is invalid", protocol.ErrBinding)
	case ViolationRecordDecode,
		ViolationRecordSchema,
		ViolationLegacyIdentity,
		ViolationSuccessorIdentity,
		ViolationIdenticalIdentity,
		ViolationProcessState,
		ViolationRecordEncode,
		ViolationHistoryDecode,
		ViolationHistorySchema,
		ViolationHistoryUnproven,
		ViolationHistoryEncode,
		ViolationExecutablePath,
		ViolationExecutableIdentity,
		ViolationLogicalIdentity,
		ViolationConfigPath:
		return protocol.ErrBinding
	}
	return protocol.ErrBinding
}

func DecodeError(invalid *ViolationError) error {
	if invalid == nil {
		return nil
	}
	switch invalid.Code {
	case ViolationRecordDecode:
		return prooferr.Classify(protocol.ErrBinding, invalid.Cause)
	case ViolationRecordSchema:
		return fmt.Errorf("%w: unsupported private migration journal schema %d", taskfault.ErrUnsupportedSchema, invalid.SchemaVersion)
	case ViolationLegacyIdentity:
		return prooferr.Classify(protocol.ErrBinding, fmt.Errorf("invalid private migration legacy identity: %w", DaemonIdentityError(asMigrationViolation(invalid.Cause))))
	case ViolationSuccessorIdentity:
		return prooferr.Classify(protocol.ErrBinding, fmt.Errorf("invalid private migration successor identity: %w", DaemonIdentityError(asMigrationViolation(invalid.Cause))))
	case ViolationIdenticalIdentity:
		return fmt.Errorf("%w: private migration journal has identical identities", protocol.ErrBinding)
	case ViolationProcessState:
		return fmt.Errorf("%w: invalid private migration predecessor state", protocol.ErrBinding)
	case ViolationRecordEncode,
		ViolationHistoryDecode,
		ViolationHistorySchema,
		ViolationHistoryUnproven,
		ViolationHistoryEncode,
		ViolationExecutablePath,
		ViolationExecutableIdentity,
		ViolationExecutableDigest,
		ViolationLogicalIdentity,
		ViolationConfigPath,
		ViolationConfigDigest,
		ViolationResolvedDigest,
		ViolationEndpointScheme,
		ViolationEndpointPath:
		return protocol.ErrBinding
	}
	return protocol.ErrBinding
}

func EncodeError(invalid *ViolationError) error {
	if invalid == nil {
		return nil
	}
	switch invalid.Code {
	case ViolationRecordSchema:
		return fmt.Errorf("%w: invalid private migration journal schema", protocol.ErrConfiguration)
	case ViolationLegacyIdentity:
		return fmt.Errorf("%w: invalid private migration legacy identity: %w", protocol.ErrConfiguration, DaemonIdentityError(asMigrationViolation(invalid.Cause)))
	case ViolationSuccessorIdentity:
		return fmt.Errorf("%w: invalid private migration successor identity: %w", protocol.ErrConfiguration, DaemonIdentityError(asMigrationViolation(invalid.Cause)))
	case ViolationIdenticalIdentity:
		return fmt.Errorf("%w: private migration identities are identical", protocol.ErrConfiguration)
	case ViolationProcessState:
		return fmt.Errorf("%w: invalid private migration predecessor state", protocol.ErrConfiguration)
	case ViolationRecordEncode:
		return fmt.Errorf("%w: marshal replacement private migration journal: %w", protocol.ErrConfiguration, invalid.Cause)
	case ViolationRecordDecode,
		ViolationHistoryDecode,
		ViolationHistorySchema,
		ViolationHistoryUnproven,
		ViolationHistoryEncode,
		ViolationExecutablePath,
		ViolationExecutableIdentity,
		ViolationExecutableDigest,
		ViolationLogicalIdentity,
		ViolationConfigPath,
		ViolationConfigDigest,
		ViolationResolvedDigest,
		ViolationEndpointScheme,
		ViolationEndpointPath:
		return protocol.ErrConfiguration
	}
	return protocol.ErrConfiguration
}

func HistoryDecodeError(invalid *ViolationError) error {
	if invalid == nil {
		return nil
	}
	switch invalid.Code {
	case ViolationHistoryDecode:
		return prooferr.Classify(protocol.ErrBinding, invalid.Cause)
	case ViolationHistorySchema:
		return fmt.Errorf("%w: unsupported private migration history schema %d", taskfault.ErrUnsupportedSchema, invalid.SchemaVersion)
	case ViolationHistoryUnproven:
		return fmt.Errorf("%w: private migration history does not prove predecessor shutdown", protocol.ErrBinding)
	case ViolationRecordDecode,
		ViolationRecordSchema,
		ViolationLegacyIdentity,
		ViolationSuccessorIdentity,
		ViolationIdenticalIdentity,
		ViolationProcessState,
		ViolationRecordEncode,
		ViolationHistoryEncode,
		ViolationExecutablePath,
		ViolationExecutableIdentity,
		ViolationExecutableDigest,
		ViolationLogicalIdentity,
		ViolationConfigPath,
		ViolationConfigDigest,
		ViolationResolvedDigest,
		ViolationEndpointScheme,
		ViolationEndpointPath:
		return EncodeError(invalid)
	}
	return EncodeError(invalid)
}

func HistoryEncodeError(invalid *ViolationError) error {
	if invalid == nil {
		return nil
	}
	if invalid.Code == ViolationHistoryEncode {
		return fmt.Errorf("%w: marshal private migration history: %w", protocol.ErrConfiguration, invalid.Cause)
	}
	if invalid.Code == ViolationHistoryUnproven {
		return fmt.Errorf("%w: private migration history does not prove predecessor shutdown", protocol.ErrBinding)
	}
	return EncodeError(invalid)
}

func asMigrationViolation(err error) *ViolationError {
	var invalid *ViolationError
	if errors.As(err, &invalid) {
		return invalid
	}
	return nil
}

func CheckDaemonIdentity(identity DaemonIdentity) error {
	return DaemonIdentityError(ValidateDaemonIdentity(identity))
}

// StepFailure classifies a failed migration step as requiring
// migration, through the shared classification owner.
func StepFailure(step string, cause error) error {
	return prooferr.Classify(protocol.ErrPrivateSupervisorMigrationRequired, fmt.Errorf("%s: %w", step, cause))
}
