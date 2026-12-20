package startup

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

type InitialOperationKind string

const (
	InitialEnsureOwn           InitialOperationKind = "ensure-own"
	InitialRecoverSaved        InitialOperationKind = "recover-saved"
	InitialPrepareContinuation InitialOperationKind = "prepare-continuation"
	InitialMigrateOwn          InitialOperationKind = "migrate-own"
	InitialRuntimeRestart      InitialOperationKind = "runtime-restart"
	InitialUpgradePreflight    InitialOperationKind = "upgrade-preflight"
)

// InitialOperation is immutable purpose and subject data owned by the accepted
// startup intent. Its zero value preserves the legacy EnsureOwn operation.
// Subject records remain authoritative; these selectors confer no authority.
type InitialOperation struct {
	Kind        InitialOperationKind            `json:"kind"`
	Source      infrabinding.SavedBindingSource `json:"source,omitzero"`
	RestartFrom StartupReference                `json:"restart_from,omitzero"`
}

func (o InitialOperation) Validate(rootID string) error {
	if err := recordid.ValidateRootID(rootID); err != nil {
		return prooferr.Classify(infraorigin.ErrIdentity, fmt.Errorf("invalid initial operation root: %w", err))
	}
	if (o.Kind == InitialRecoverSaved || o.Kind == InitialPrepareContinuation) && o.Source.RootID != rootID {
		return infraorigin.ErrIdentity
	}
	return o.validateSubject()
}

func (o InitialOperation) validateSubject() error {
	if o.Kind != InitialRuntimeRestart && o.RestartFrom != (StartupReference{}) {
		return infraorigin.ErrIdentity
	}
	switch o.Kind {
	case "", InitialEnsureOwn, InitialMigrateOwn, InitialUpgradePreflight:
		if o.Source != (infrabinding.SavedBindingSource{}) {
			return fmt.Errorf("%w: initial operation has an unexpected subject", infraorigin.ErrIdentity)
		}
	case InitialPrepareContinuation:
		if o.Source.Kind != infrabinding.SavedBindingTaskMetadata {
			return infraorigin.ErrIdentity
		}
		fallthrough
	case InitialRecoverSaved:
		return o.Source.Validate()
	case InitialRuntimeRestart:
		if o.Source != (infrabinding.SavedBindingSource{}) {
			return infraorigin.ErrIdentity
		}
		return o.RestartFrom.Validate()
	default:
		return fmt.Errorf("%w: unknown initial operation", infraorigin.ErrIdentity)
	}
	return nil
}

func (o InitialOperation) Normalized() InitialOperation {
	if o.Kind == InitialEnsureOwn {
		return InitialOperation{}
	}
	return o
}

// A present empty kind must not alias the omitted legacy value. Decode through
// a distinct representation to retain strict nested field checks without
// recursively invoking this method.
func (o *InitialOperation) UnmarshalJSON(data []byte) error {
	type representation InitialOperation
	var decoded representation
	if err := controlrecord.DecodeStrict(data, &decoded); err != nil {
		return err
	}
	if decoded.Kind == "" {
		return fmt.Errorf("%w: present initial operation requires a kind", infraorigin.ErrIdentity)
	}
	if decoded.Kind == InitialUpgradePreflight {
		// This purpose carries no subject, including an explicitly supplied zero.
		var passive struct {
			Kind InitialOperationKind `json:"kind"`
		}
		if err := controlrecord.DecodeStrict(data, &passive); err != nil {
			return err
		}
	}
	operation := InitialOperation(decoded)
	if err := operation.validateSubject(); err != nil {
		return err
	}
	*o = operation
	return nil
}
