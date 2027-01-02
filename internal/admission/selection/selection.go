package selection

import (
	"errors"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	admissionrequest "github.com/hishamkaram/delegation-layer/internal/admission/request"
	admissionstatic "github.com/hishamkaram/delegation-layer/internal/admission/static"
	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// Request is one automatic dispatch before it has a provider.
type Request struct {
	Root, RootID, TaskID, Cwd string
	Config                    taskrequest.TaskConfig
	// InteractionUnsettled leaves the mode to each provider's default. The zero
	// value uses Config.Interactive as the choice.
	InteractionUnsettled bool
	Brief                []byte
	BudgetIntent         policy.BudgetIntent
}

// Choice is the picked provider and the interaction mode its task starts in.
type Choice struct {
	Provider    string
	Interactive bool
}

// SelectAutoProvider picks the first provider that is ready for the request. A
// provider whose interactive default cannot serve the request is skipped, never
// started as ordinary.
func SelectAutoProvider(options admissionstatic.StaticOptions, request Request) (Choice, error) {
	requested, err := taskrequest.ResolveRequestedPermission(request.Config)
	if err != nil {
		return Choice{}, err
	}
	request.Config = requested
	var refused refusals
	for _, description := range options.Catalog.Descriptions() {
		refused.supportedModes = append(refused.supportedModes, description.SupportedModes...)
		if !declares(description, requested) {
			continue
		}
		candidate, err := request.candidate(description)
		if err != nil {
			return Choice{}, err
		}
		if err = validateCandidate(options, request, candidate); err != nil {
			refused.add(description.ID, err)
			continue
		}
		return Choice{Provider: description.ID, Interactive: candidate.RequestedConfig.Interactive}, nil
	}
	return Choice{}, refused.err(requested.Permission)
}

// declares reports whether a provider offers the permission and an explicitly
// chosen interaction at all.
func declares(description providercontract.Description, requested taskrequest.TaskConfig) bool {
	if requested.Interactive && !slices.Contains(description.SupportedOptions, providercontract.OptionInteractive) {
		return false
	}
	return slices.Contains(description.SupportedModes, requested.Permission)
}

// candidate builds the task record this provider would start.
func (r Request) candidate(description providercontract.Description) (taskspec.TaskRecord, error) {
	budget, err := policy.ResolveExecutionBudget(description.ID, r.Config.Budget, r.BudgetIntent)
	if err != nil {
		return taskspec.TaskRecord{}, err
	}
	config := r.Config
	config.Budget = budget.String()
	config.Interactive = interactionmode.Settle(config.Interactive, r.InteractionUnsettled, description.DefaultInteractive)
	return admissionrequest.BuildRequest(r.RootID, r.TaskID, description.ID, r.Cwd, config, r.Brief, nil)
}

// validateCandidate checks the brief only for a provider's own default: another
// provider can then still take it. A caller's choice holds for every provider,
// so its brief is refused where the task would be created.
func validateCandidate(options admissionstatic.StaticOptions, request Request, candidate taskspec.TaskRecord) error {
	defaulted := request.InteractionUnsettled && candidate.RequestedConfig.Interactive
	validate := func(record taskspec.TaskRecord) error {
		err := admissionstatic.ValidateStatic(options, request.Root, record)
		if err != nil || !defaulted {
			return err
		}
		return providerpermission.ValidateBrief(request.Brief, record.RequestedConfig.Interactive)
	}
	err := validate(candidate)
	if defaulted && unsupported(err) {
		return interactionmode.CheckDefault(candidate, validate)
	}
	return err
}

// unsupported reports a refusal that names a part of the request, which the
// ordinary mode might not need.
func unsupported(err error) bool {
	return errors.Is(err, providerpermission.ErrUnsupportedOption) ||
		errors.Is(err, providerpermission.ErrUnsupportedCwdEncoding) ||
		errors.Is(err, providerpermission.ErrUnsupportedBriefEncoding)
}
