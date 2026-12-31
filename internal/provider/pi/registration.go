package pi

import (
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	pidisplay "github.com/hishamkaram/delegation-layer/internal/provider/pi/display"
	piinteraction "github.com/hishamkaram/delegation-layer/internal/provider/pi/interaction"
	piruntime "github.com/hishamkaram/delegation-layer/internal/provider/pi/runtime"
	pistream "github.com/hishamkaram/delegation-layer/internal/provider/pi/stream"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// Description returns Pi's static request capabilities. Executable and flag
// compatibility are checked by the shared supervised runtime probe.
func Description() providercontract.Description {
	return providercontract.Description{
		ID:             picontract.Provider,
		Interaction:    taskinteraction.InteractionCapabilities{SupportedModes: []string{picontract.ModeReadOnly, picontract.ModeWorkspaceWrite}, Steering: true},
		SupportedModes: []string{picontract.ModeReadOnly, picontract.ModeWorkspaceWrite},
		SupportedOptions: []string{
			providercontract.OptionInteractive,
			providercontract.OptionContinuation,
			providercontract.OptionEffort,
			providercontract.OptionModel,
		},
		Continuation: providercontract.ContinuationNative,
		ReadOnly:     providercontract.ReadOnlyCapability{Supported: true, Mechanism: providercontract.ReadOnlyToolAllowlist, Containment: providercontract.ReadOnlyProviderOwned},
		Runtime:      piruntime.RuntimeRequirements(),
		Discoverable: true,
	}
}

// Registration returns Pi's native interpreters. The workspace-write
// interpreter selects the documented built-in write tools while Pi owns its
// permission behavior and extensions.
func Registration() commonprovider.Registration {
	return commonprovider.Registration{
		Description:          Description(),
		Prepare:              PrepareCandidate,
		PrepareExisting:      PrepareExistingCandidate,
		PrepareSuccessor:     PrepareSuccessorCandidate,
		ValidateContinuation: validateContinuation,
		Display:              pidisplay.ForTask,
		Interpreters: []predicate.Interpreter{
			pistream.NewInterpreter(picontract.ModeReadOnly),
			pistream.NewInterpreter(picontract.ModeWorkspaceWrite),
			piinteraction.NewInterpreter(picontract.ModeReadOnly),
			piinteraction.NewInterpreter(picontract.ModeWorkspaceWrite),
			pistream.NewHistoricalV9Interpreter(picontract.ModeReadOnly),
			pistream.NewHistoricalV9Interpreter(picontract.ModeWorkspaceWrite),
			pistream.NewPreOutcomeInterpreter(picontract.ModeReadOnly),
			pistream.NewPreOutcomeInterpreter(picontract.ModeWorkspaceWrite),
			pistream.NewHistoricalV7Interpreter(picontract.ModeWorkspaceWrite),
			pistream.NewHistoricalV5Interpreter(picontract.ModeReadOnly),
			pistream.NewHistoricalV5Interpreter(picontract.ModeWorkspaceWrite),
			pistream.NewHistoricalV4Interpreter(picontract.ModeReadOnly),
			pistream.NewHistoricalV4Interpreter(picontract.ModeWorkspaceWrite),
			pistream.NewHistoricalV3Interpreter(picontract.ModeReadOnly),
			pistream.NewHistoricalV3Interpreter(picontract.ModeWorkspaceWrite),
			pistream.NewReadOnlyV2Interpreter(),
			pistream.NewLegacyInterpreter(),
		},
	}
}

func validateContinuation(predecessor taskspec.TaskRecord, _ taskmeta.MetaRecord, successor taskspec.TaskRecord) error {
	if predecessor.CanonicalCwd != successor.CanonicalCwd {
		// Pi's exact-session resume searches globally and prompts to fork when
		// the stored session belongs to another workspace. Delegate
		// cannot answer that prompt while preserving session identity.
		return taskfault.ErrIdentityMismatch
	}
	return nil
}
