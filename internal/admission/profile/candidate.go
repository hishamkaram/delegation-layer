package profile

import (
	"errors"
	"slices"

	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func (profiles Profiles) Prepare(root string, req taskspec.TaskRecord) (providercandidate.ProfileCandidate, error) {
	environment, err := profiles.scopeEnvironment()
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	candidate, err := profiles.candidates.Current(req, environment)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	return validatePreparedCandidate(root, req, candidate)
}

func (profiles Profiles) Refresh(root string, req taskspec.TaskRecord, admitted providercandidate.ProfileCandidate) (providercandidate.ProfileCandidate, error) {
	if admitted.Inspection == nil || admitted.Inspection.Runtime == nil {
		return admitted, nil
	}
	current, err := profiles.Prepare(root, req)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	if current.Inspection == nil || current.Inspection.Runtime == nil {
		return providercandidate.ProfileCandidate{}, task.ErrEvidenceFault
	}
	if current.Directory != admitted.Directory || !slices.Equal(current.WritableRoots, admitted.WritableRoots) {
		return providercandidate.ProfileCandidate{}, task.ErrEvidenceFault
	}
	admittedCapability, err := providerinspection.RuntimeInspectionContractDigest(*admitted.Inspection)
	if err != nil {
		return providercandidate.ProfileCandidate{}, task.ErrEvidenceFault
	}
	currentCapability, err := providerinspection.RuntimeInspectionContractDigest(*current.Inspection)
	if err != nil || currentCapability != admittedCapability {
		return providercandidate.ProfileCandidate{}, task.ErrEvidenceFault
	}
	return current, nil
}

func (profiles Profiles) ForWorker(root string, req taskspec.TaskRecord, meta *taskmeta.MetaRecord) (providercandidate.ProfileCandidate, error) {
	environment, err := profiles.scopeEnvironment()
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	candidate, historical, err := profiles.candidates.ForTask(req, meta, environment)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	if !historical {
		return validatePreparedCandidate(root, req, candidate)
	}
	if err = candidate.ValidateStatePlacement(root); err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	return candidate, nil
}

// statePlacementError retains the placement stage across candidate preparation.
// The wrapped owner error remains the authority for error identity and details.
type statePlacementError struct{ cause error }

func (e *statePlacementError) Error() string { return e.cause.Error() }
func (e *statePlacementError) Unwrap() error { return e.cause }

func validatePreparedCandidate(root string, req taskspec.TaskRecord, candidate providercandidate.ProfileCandidate) (providercandidate.ProfileCandidate, error) {
	if candidate.Directory != req.CanonicalCwd || candidate.Finalize == nil {
		return providercandidate.ProfileCandidate{}, providercontract.ErrProfileUnavailable
	}
	if err := candidate.ValidateStatePlacement(root); err != nil {
		return providercandidate.ProfileCandidate{}, &statePlacementError{cause: err}
	}
	if candidate.Inspection != nil {
		definition, _, snapshotErr := candidate.Inspection.Snapshot()
		if snapshotErr != nil {
			return providercandidate.ProfileCandidate{}, snapshotErr
		}
		candidate.Inspection = &definition
	}
	return candidate, nil
}

// PlacementFailed reports the stage without exposing the private wrapper.
func PlacementFailed(err error) bool {
	var placement *statePlacementError
	return errors.As(err, &placement)
}
