// Package ccr prepares foreground Claude Code Router turns for the shared supervisor.
package ccr

import (
	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	ccrcontinuation "github.com/hishamkaram/delegation-layer/internal/provider/ccr/continuation"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	ccrcredential "github.com/hishamkaram/delegation-layer/internal/provider/ccr/credential"
	ccrdisplay "github.com/hishamkaram/delegation-layer/internal/provider/ccr/display"
	ccrmodels "github.com/hishamkaram/delegation-layer/internal/provider/ccr/models"
	clstream "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

// Registration makes each current follow-up reference the single direct
// offline recovery target for the sealed sources sharing its launch shape:
// route-preserving v5, v4, and v3 recover as v7; modeled v5/v4/v3 and the
// legacy v2/v1 launches recover as v7-modeled. Every earlier reference is
// replay-only. The principal-only advisory v6 references share the current
// verdict rules, so they are not recovery sources: a recheck could only reject
// again. The read-only projection v7 reference, sealed before failed-request
// classification, is replay-only for the same reason. The interactive
// references recover nothing: no earlier interactive CCR task exists.
func Registration() commonprovider.Registration {
	builders := []func(mode string) (predicate.Interpreter, error){
		func(mode string) (predicate.Interpreter, error) {
			return ccrcredential.NewInteractive(ccrcontract.InteractionReference(mode, true))
		},
		func(mode string) (predicate.Interpreter, error) {
			return ccrcredential.NewInteractive(ccrcontract.InteractionReference(mode, false))
		},
		func(mode string) (predicate.Interpreter, error) {
			return ccrcredential.New(ccrcontract.Reference(mode), ccrcontract.ScopedReference(mode, true), ccrcontract.PreAttributionReference(mode, true), ccrcontract.PreCredentialReference(mode, true))
		},
		func(mode string) (predicate.Interpreter, error) {
			return ccrcredential.New(ccrcontract.ModeledReference(mode), ccrcontract.ScopedReference(mode, false), ccrcontract.PreAttributionReference(mode, false),
				ccrcontract.PreCredentialReference(mode, false), ccrcontract.PreviousReference(mode), ccrcontract.HistoricalReference(mode))
		},
		func(mode string) (predicate.Interpreter, error) {
			return ccrcredential.Wrap(clstream.NewAttributedStreamInterpreterWithRecovery(ccrcontract.AdvisoryReference(mode, true)))
		},
		func(mode string) (predicate.Interpreter, error) {
			return ccrcredential.Wrap(clstream.NewAttributedStreamInterpreterWithRecovery(ccrcontract.AdvisoryReference(mode, false)))
		},
		func(mode string) (predicate.Interpreter, error) {
			return ccrcredential.NewScoped(ccrcontract.ScopedReference(mode, true))
		},
		func(mode string) (predicate.Interpreter, error) {
			return ccrcredential.NewScoped(ccrcontract.ScopedReference(mode, false))
		},
		func(mode string) (predicate.Interpreter, error) {
			return ccrcredential.NewPreAttribution(ccrcontract.PreAttributionReference(mode, true))
		},
		func(mode string) (predicate.Interpreter, error) {
			return ccrcredential.NewPreAttribution(ccrcontract.PreAttributionReference(mode, false))
		},
		func(mode string) (predicate.Interpreter, error) {
			return clstream.NewStreamInterpreter(ccrcontract.PreCredentialReference(mode, true))
		},
		func(mode string) (predicate.Interpreter, error) {
			return clstream.NewStreamInterpreter(ccrcontract.PreCredentialReference(mode, false))
		},
		func(mode string) (predicate.Interpreter, error) {
			return clstream.NewStreamInterpreter(ccrcontract.PreviousReference(mode))
		},
		func(mode string) (predicate.Interpreter, error) {
			return clstream.NewHistoricalStreamInterpreter(ccrcontract.HistoricalReference(mode))
		},
	}
	interpreters := make([]predicate.Interpreter, 0, 2*len(builders)+1)
	for _, build := range builders {
		for _, mode := range []string{config.ModeReadOnly, config.ModeWorkspaceWrite} {
			interpreter, err := build(mode)
			if err != nil {
				panic(err)
			} // Immutable compiled contract.
			interpreters = append(interpreters, interpreter)
		}
	}
	projection, err := ccrcredential.Wrap(clstream.NewProjectionStreamInterpreter(ccrcontract.ProjectionReference(config.ModeReadOnly)))
	if err != nil {
		panic(err)
	} // Immutable compiled contract.
	interpreters = append(interpreters, projection)
	return commonprovider.Registration{
		Description: providercontract.Description{
			ByteCwd: true,
			ID:      ccrcontract.Provider, Discoverable: true,
			Interaction:      taskinteraction.InteractionCapabilities{SupportedModes: []string{config.ModeReadOnly, config.ModeWorkspaceWrite}, Clarification: true, Steering: true},
			SupportedModes:   []string{config.ModeReadOnly, config.ModeWorkspaceWrite},
			SupportedOptions: []string{providercontract.OptionInteractive, providercontract.OptionModel, providercontract.OptionEffort, providercontract.OptionContinuation},
			RequiredOptions:  []string{providercontract.OptionModel},
			Continuation:     providercontract.ContinuationNative,
			ReadOnly:         providercontract.ReadOnlyCapability{Supported: true, Mechanism: providercontract.ReadOnlyNativePlan, Containment: providercontract.ReadOnlyProviderOwned},
			Runtime:          ccrcontract.RuntimeRequirements(),
		},
		Prepare: PrepareCandidate, PrepareExisting: PrepareExistingCandidate, PrepareSuccessor: PrepareSuccessorCandidate,
		ValidateContinuation: ccrcontinuation.Validate,
		Display:              ccrdisplay.ForTask,
		Models:               ccrmodels.ModelDiscovery, Interpreters: interpreters,
	}
}
