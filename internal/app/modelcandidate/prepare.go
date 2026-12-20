package modelcandidate

import (
	"fmt"
	"slices"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/config"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// Prepare prepares the provider directly in the composition's
// launch scope: the caller's for the models command and the saved binding's
// for an inspection worker.
func Prepare(catalog commonprovider.Catalog, environment []string, root string, req taskspec.TaskRecord) (providercandidate.ProfileCandidate, error) {
	registration, err := catalog.Lookup(req.Provider)
	if err != nil || registration.Models == nil || registration.Prepare == nil {
		return providercandidate.ProfileCandidate{}, admissionfailure.WithStage("select-provider", providercontract.ErrProfileUnavailable)
	}
	if environment == nil {
		return providercandidate.ProfileCandidate{}, admissionfailure.WithStage("prepare-provider", fmt.Errorf("%w: model discovery launch environment was not captured", task.ErrEvidenceFault))
	}
	candidate, err := registration.Prepare(req, slices.Clone(environment))
	if err != nil {
		return candidate, admissionfailure.WithStage("prepare-provider", err)
	}
	if candidate.Inspection == nil {
		return candidate, admissionfailure.WithStage("select-provider", providercontract.ErrProfileUnavailable)
	}
	models := registration.Models()
	definition := *candidate.Inspection
	definition.Revision = providercontract.ModelsRevision
	definition.Models = &models
	definition.Arguments, definition.Runtime, definition.Project, definition.Remote = nil, nil, nil, nil
	definition, _, err = definition.Snapshot()
	if err != nil {
		return candidate, err
	}
	candidate.Inspection = &definition
	if err = candidate.ValidateStatePlacement(root); err != nil {
		return candidate, err
	}
	if candidate.Directory != req.CanonicalCwd || config.ValidateProvider(req.Provider) != nil {
		return candidate, admissionfailure.WithStage("select-provider", providercontract.ErrProfileUnavailable)
	}
	return candidate, nil
}
