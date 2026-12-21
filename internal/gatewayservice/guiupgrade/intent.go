package guiupgrade

import (
	"errors"

	sourceconflict "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/sourceconflict"
)

func (r *Request) RetainNoStartIntent(previous Request) error {
	if r.SavedSource != previous.SavedSource {
		return sourceconflict.NewSourceConflict(sourceconflict.ConflictNoStartIntent, sourceconflict.ConflictSavedSourceChanged)
	}
	if (previous.ExpectedOperation != "" || previous.NoNewNativeOperation) && r.Executable != previous.Executable {
		return sourceconflict.NewSourceConflict(sourceconflict.ConflictNoStartIntent, sourceconflict.ConflictSelectedExecutableChanged)
	}
	r.ExpectedOperation, r.NoNewNativeOperation = previous.ExpectedOperation, previous.NoNewNativeOperation
	return nil
}

func (r *Request) RetainRetryIntent(previous Request, result Result) error {
	value, err := result.PublicUpgrade()
	if err != nil {
		return errors.Join(ErrRecord, err)
	}
	if pending, pendingErr := result.normalMaintenancePending(previous, value); pending || pendingErr != nil {
		if pendingErr != nil {
			return pendingErr
		}
		if r.SavedSource != previous.SavedSource {
			return sourceconflict.NewSourceConflict(sourceconflict.ConflictMaintenancePendingIntent, sourceconflict.ConflictSavedSourceChanged)
		}
		if r.Executable != previous.Executable {
			return sourceconflict.NewSourceConflict(sourceconflict.ConflictMaintenancePendingIntent, sourceconflict.ConflictSelectedExecutableChanged)
		}
		r.ExpectedOperation, r.NoNewNativeOperation = "", false
		return nil
	}
	fresh, err := result.initialVerificationFailure(previous)
	if err != nil {
		return err
	}
	if !fresh && r.Executable != previous.Executable {
		return sourceconflict.NewSourceConflict(sourceconflict.ConflictRetryIntent, sourceconflict.ConflictSelectedExecutableChanged)
	}
	if !fresh {
		return r.RetainIntent(previous, result)
	}
	if r.SavedSource != previous.SavedSource {
		return sourceconflict.NewSourceConflict(sourceconflict.ConflictRetryIntent, sourceconflict.ConflictSavedSourceChanged)
	}
	r.ExpectedOperation, r.NoNewNativeOperation = "", false
	return nil
}

func (r Result) initialVerificationFailure(previous Request) (bool, error) {
	if r.ExitCode == 0 || r.Pending || r.OperationID != "" || previous.ExpectedOperation != "" || previous.NoNewNativeOperation {
		return false, nil
	}
	value, err := r.PublicUpgrade()
	if err != nil {
		return false, errors.Join(ErrRecord, err)
	}
	progress := value.Upgrade
	return progress != nil && progress.Phase == "verify_initial_installation" && progress.Supervisor == (PublicSupervisor{}) && !progress.Native.RootContextMatches && !progress.Native.CapabilitiesVerified, nil
}

func (r *Request) RetainIntent(previous Request, result Result) error {
	intended := Source{Executable: previous.Executable, Root: previous.Root, Context: previous.ExpectedRoot}
	if r.SavedSource != previous.SavedSource && r.SavedSource != intended {
		return sourceconflict.NewSourceConflict(sourceconflict.ConflictRetainedSource, sourceconflict.ConflictSavedSourceChanged)
	}
	if handled, err := r.retainGUIConstraints(previous, result); handled || err != nil {
		return err
	}
	if result.Pending {
		if r.SavedSource != previous.SavedSource {
			return sourceconflict.NewSourceConflict(sourceconflict.ConflictPendingSource, sourceconflict.ConflictSavedSourceChanged)
		}
		r.ExpectedOperation = result.OperationID
		return nil
	}
	if result.OperationID != "" {
		r.ExpectedOperation = result.OperationID
		return nil
	}
	return r.retainGUIWorkflow(result)
}

func (r *Request) retainGUIConstraints(previous Request, result Result) (bool, error) {
	r.NoNewNativeOperation, r.ExpectedOperation = previous.NoNewNativeOperation, previous.ExpectedOperation
	if r.ExpectedOperation != "" && result.OperationID != "" && result.OperationID != r.ExpectedOperation {
		return false, ErrRecord
	}
	if r.NoNewNativeOperation {
		if result.OperationID != "" || result.Pending {
			return false, ErrRecord
		}
		return true, nil
	}
	return r.ExpectedOperation != "", nil
}

func (r *Request) retainGUIWorkflow(result Result) error {
	value, err := result.PublicUpgrade()
	if err != nil {
		return errors.Join(ErrRecord, err)
	}
	if value.Upgrade == nil {
		return nil
	}
	if value.Upgrade.Phase == "verify_current_installation" && value.Upgrade.Supervisor == (PublicSupervisor{}) && !value.Upgrade.Native.RootContextMatches && !value.Upgrade.Native.CapabilitiesVerified {
		// Final observation followed omitted maintenance or a positively
		// successful no-operation Ensure. Retry retains all pins and reduces
		// authority: no new Native operation.
		r.NoNewNativeOperation = true
		return nil
	}
	if value.Upgrade.Native.RootContextMatches && value.Upgrade.Native.CapabilitiesVerified {
		r.NoNewNativeOperation = true
		return nil
	}
	switch value.Upgrade.Phase {
	case "preview", "quiesce_connector", "migrate_installation":
		return nil
	default:
		return ErrUnknown
	}
}

// InitialRetainedCurrentTransition is the one pure authority for the initial
// narrowing, including crash recovery's recognition of its published successor.
// Fresh IDs/deadlines differ; scope, saved source, target and captured PATH do not.
func InitialRetainedCurrentTransition(previous, next Request, result Result) (bool, error) {
	if previous.NoNewNativeOperation || previous.ExpectedOperation != "" || result.ExitCode != 1 || result.Pending || result.OperationID != "" || result.Phase != "" {
		return false, nil
	}
	if !sameRetainedCurrentIntent(previous, next) {
		return false, nil
	}
	value, err := result.PublicUpgrade()
	if err != nil {
		return false, errors.Join(ErrRecord, err)
	}
	progress := value.Upgrade
	return progress != nil && progress.Phase == "supervisor_transition" && progress.Supervisor == (PublicSupervisor{}) && !progress.Native.RootContextMatches && !progress.Native.CapabilitiesVerified, nil
}

func sameRetainedCurrentIntent(previous, next Request) bool {
	return next.Profile == previous.Profile && next.Root == previous.Root && next.ExpectedRoot == previous.ExpectedRoot && next.SavedSource == previous.SavedSource && next.Executable == previous.Executable && next.RuntimePATH == previous.RuntimePATH && next.PATHSource == "prior_receipt" && next.Accepted == previous.Accepted && next.NoNewNativeOperation && next.ExpectedOperation == ""
}

func (requested Request) CheckRetainedScope(previous Request) error {
	if requested.Profile != previous.Profile || requested.Root != previous.Root || requested.ExpectedRoot != previous.ExpectedRoot {
		return sourceconflict.NewSourceConflict(sourceconflict.ConflictRetainedScope, sourceconflict.ConflictScopeChanged)
	}
	return nil
}

func (requested *Request) RetainStagedIntent(previous Request) {
	requested.SavedSource = previous.SavedSource
	requested.ExpectedOperation = previous.ExpectedOperation
	requested.NoNewNativeOperation = previous.NoNewNativeOperation
}

func (requested *Request) UsePriorPATH(previous Request) {
	requested.RuntimePATH, requested.PATHSource = previous.RuntimePATH, "prior_receipt"
}

func (requested *Request) SelectRuntimePATH(invoking, path string, present bool) {
	requested.RuntimePATH, requested.PATHSource = invoking, "invoking_user"
	if present {
		requested.RuntimePATH, requested.PATHSource = path, "existing_definition"
	}
}
