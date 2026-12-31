package opencode

import (
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	acpprotocol "github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp"
	ocdisplay "github.com/hishamkaram/delegation-layer/internal/provider/opencode/display"
	oclaunch "github.com/hishamkaram/delegation-layer/internal/provider/opencode/launch"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/runstream"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

// Description returns static OpenCode request capabilities. The executable
// and its command flags are checked by the shared supervised runtime probe.
func Description() providercontract.Description {
	return providercontract.Description{
		ID: oclaunch.Provider,
		// Whether a turn takes guidance is known only once OpenCode answers, and
		// the task's own ready event says so.
		Interaction:    taskinteraction.InteractionCapabilities{SupportedModes: []string{oclaunch.ModeReadOnly, oclaunch.ModeWorkspaceWrite}, Clarification: true, Steering: true},
		SupportedModes: []string{oclaunch.ModeReadOnly, oclaunch.ModeWorkspaceWrite},
		SupportedOptions: []string{
			providercontract.OptionInteractive,
			providercontract.OptionContinuation,
			providercontract.OptionEffort,
			providercontract.OptionModel,
		},
		Continuation: providercontract.ContinuationNative,
		ReadOnly:     providercontract.ReadOnlyCapability{Supported: true, Mechanism: providercontract.ReadOnlyNativePlan, Containment: providercontract.ReadOnlyProviderOwned},
		Runtime:      oclaunch.RuntimeRequirements(),
		Discoverable: true,
	}
}

// Registration returns OpenCode's explicit catalog entry. Each permission
// mode has a distinct predicate reference because mode is part of the
// immutable output contract. The acp-v2 and interactive interpreters
// serve fresh tasks; acp-v1 and every run revision stay registered for admitted records and
// their evidence.
func Registration() commonprovider.Registration {
	return commonprovider.Registration{
		Description:      Description(),
		Prepare:          PrepareCandidate,
		PrepareExisting:  PrepareExistingCandidate,
		PrepareSuccessor: PrepareSuccessorCandidate,
		Display:          ocdisplay.ForTask,
		Interpreters: []predicate.Interpreter{
			acpprotocol.NewInterpreter(oclaunch.ModeReadOnly),
			acpprotocol.NewInterpreter(oclaunch.ModeWorkspaceWrite),
			acpprotocol.NewInteractiveInterpreter(oclaunch.ModeReadOnly),
			acpprotocol.NewInteractiveInterpreter(oclaunch.ModeWorkspaceWrite),
			acpprotocol.NewV1Interpreter(oclaunch.ModeReadOnly),
			acpprotocol.NewV1Interpreter(oclaunch.ModeWorkspaceWrite),
			runstream.NewInterpreter(oclaunch.ModeReadOnly),
			runstream.NewInterpreter(oclaunch.ModeWorkspaceWrite),
			runstream.NewHistoricalCurrentV4Interpreter(oclaunch.ModeReadOnly),
			runstream.NewHistoricalCurrentV4Interpreter(oclaunch.ModeWorkspaceWrite),
			runstream.NewHistoricalCurrentV3Interpreter(oclaunch.ModeReadOnly),
			runstream.NewHistoricalCurrentV3Interpreter(oclaunch.ModeWorkspaceWrite),
			runstream.NewHistoricalCurrentInterpreter(oclaunch.ModeReadOnly),
			runstream.NewHistoricalCurrentInterpreter(oclaunch.ModeWorkspaceWrite),
			runstream.NewLegacyInterpreter(oclaunch.ModeReadOnly),
			runstream.NewLegacyInterpreter(oclaunch.ModeWorkspaceWrite),
		},
	}
}
