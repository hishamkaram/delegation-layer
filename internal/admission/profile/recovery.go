package profile

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionbinding"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionid"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/nativefacts"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	inspectionprobe "github.com/hishamkaram/delegation-layer/internal/inspection/probe"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func (profiles Profiles) Existing(root string, req taskspec.TaskRecord, meta taskmeta.MetaRecord) (providercandidate.ProfileCandidate, json.RawMessage, error) {
	return profiles.ExistingContext(context.Background(), root, req, meta)
}

func (profiles Profiles) ExistingContext(ctx context.Context, root string, req taskspec.TaskRecord, meta taskmeta.MetaRecord) (providercandidate.ProfileCandidate, json.RawMessage, error) {
	candidate, err := profiles.ForWorker(root, req, &meta)
	if err != nil {
		return providercandidate.ProfileCandidate{}, nil, err
	}
	if meta.RuntimePreflightSHA256 != "" {
		if err = ValidatePendingRuntimeCandidate(candidate, meta); err != nil {
			return providercandidate.ProfileCandidate{}, nil, err
		}
		return candidate, nil, nil
	}
	if candidate.Inspection == nil {
		return candidate, nil, nil
	}
	facts, err := profiles.storedFactsContext(ctx, root, req, meta, candidate)
	return candidate, facts, err
}

func (profiles Profiles) storedFactsContext(ctx context.Context, root string, req taskspec.TaskRecord, meta taskmeta.MetaRecord, candidate providercandidate.ProfileCandidate) (facts json.RawMessage, resultErr error) {
	store, err := profiles.openStore(ctx, root)
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, store.Close()) }()
	operation, err := inspectionid.LoadInspectionOperationContext(ctx, store, req)
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	if err = inspectionbinding.ValidateInspectionCandidate(ctx, operation, req, candidate); err != nil {
		return nil, err
	}
	if !supervisorref.SameSupervisorIdentity(operation.Request().Binding.Supervisor, meta.SupervisorConfig) {
		return nil, task.ErrEvidenceFault
	}
	return operation.ReadProofContext(ctx)
}

func (profiles Profiles) Fresh(root string, req taskspec.TaskRecord, meta taskmeta.MetaRecord, scope execution.PreflightScope) (execution.Plan, error) {
	candidate, facts, err := profiles.ExistingContext(scope.Context(), root, req, meta)
	if err != nil {
		return execution.Plan{}, err
	}
	if candidate.Inspection != nil {
		freshFacts, inspectErr := inspectionprobe.Inspect(scope, *candidate.Inspection)
		if inspectErr != nil {
			return execution.Plan{}, inspectErr
		}
		// Runtime-only journals from before capability digests were recorded do
		// not contain enough information to compare command shape. The current
		// supervised probe is therefore authoritative for those records. Native
		// projections remain bound to their admission proof: canonical equality,
		// or a validated difference the candidate's recorded launch accepts.
		if !candidate.Inspection.RuntimeOnly() {
			if err = nativefacts.ValidateRefresh(candidate, facts, freshFacts); err != nil {
				return execution.Plan{}, err
			}
		}
		facts = freshFacts
	}
	profile, err := FinalizeCandidate(candidate, req, facts)
	if err != nil {
		return execution.Plan{}, err
	}
	if err = matchPreparedProfile(candidate, profile, req, meta); err != nil {
		return execution.Plan{}, err
	}
	if err = profile.ValidateStatePlacement(root); err != nil {
		return execution.Plan{}, err
	}
	return profile.Plan, nil
}
