package antigravity

import (
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	acpprotocol "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/acp"
	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	agydisplay "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream"
	agyruntime "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/runtime"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

// Description returns the static capabilities of the agy adapter. Runtime
// availability and flag compatibility are checked when a task is prepared.
func Description() providercontract.Description {
	return providercontract.Description{
		ID:               agycontract.Provider,
		Interaction:      taskinteraction.InteractionCapabilities{SupportedModes: []string{agycontract.ModeReadOnly, agycontract.ModeWorkspaceWrite}, Clarification: true, Steering: true},
		SupportedModes:   []string{agycontract.ModeReadOnly, agycontract.ModeWorkspaceWrite},
		SupportedOptions: []string{providercontract.OptionInteractive, providercontract.OptionContinuation, providercontract.OptionEffort, providercontract.OptionModel, providercontract.OptionNativeTimeout},
		Continuation:     providercontract.ContinuationNative,
		ReadOnly:         providercontract.ReadOnlyCapability{Supported: true, Mechanism: providercontract.ReadOnlyNativePlan, Containment: providercontract.ReadOnlyProviderOwned},
		Runtime:          agyruntime.RuntimeRequirements(),
		Discoverable:     true,
	}
}

// Registration returns agy's explicit catalog entry. Historical envelope and
// record revisions remain available for replay; fresh preparation selects the
// current record or interactive interpreter and requests a supervised runtime probe.
func Registration() commonprovider.Registration {
	return commonprovider.Registration{
		Description:      Description(),
		Prepare:          PrepareCandidate,
		PrepareExisting:  PrepareExistingCandidate,
		PrepareSuccessor: PrepareSuccessorCandidate,
		Display:          agydisplay.ForTask,
		Interpreters: []predicate.Interpreter{
			printstream.NewPrintInterpreter(),
			printstream.NewHistoricalCurrentPrintInterpreter(),
			printstream.NewHistoricalCurrentPrintInterpreterForMode(agycontract.ModeReadOnly),
			printstream.NewCurrentPrintInterpreter(),
			printstream.NewCurrentPrintInterpreterForMode(agycontract.ModeReadOnly),
			printstream.NewHistoricalRecordPrintInterpreter(agycontract.ModeWorkspaceWrite),
			printstream.NewHistoricalRecordPrintInterpreter(agycontract.ModeReadOnly),
			printstream.NewRecordPrintInterpreter(agycontract.ModeWorkspaceWrite),
			printstream.NewRecordPrintInterpreter(agycontract.ModeReadOnly),
			acpprotocol.NewInterpreter(agycontract.ModeWorkspaceWrite),
			acpprotocol.NewInterpreter(agycontract.ModeReadOnly),
		},
	}
}
