package codex

import (
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxdisplay "github.com/hishamkaram/delegation-layer/internal/provider/codex/display"
	cxinteraction "github.com/hishamkaram/delegation-layer/internal/provider/codex/interaction"
	cxruntime "github.com/hishamkaram/delegation-layer/internal/provider/codex/runtime"
	cxstream "github.com/hishamkaram/delegation-layer/internal/provider/codex/stream"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// Description returns Codex's static request capabilities. The executable
// and its supported flags are checked by the shared supervised inspection
// before a task is finalized for launch.
func Description() providercontract.Description {
	return providercontract.Description{
		ID:               cxcontract.Provider,
		Interaction:      taskinteraction.InteractionCapabilities{SupportedModes: []string{cxcontract.Mode, cxcontract.WorkspaceWriteMode, cxcontract.UnrestrictedMode}, Clarification: true, Steering: true},
		SupportedModes:   []string{cxcontract.Mode, cxcontract.WorkspaceWriteMode, cxcontract.UnrestrictedMode},
		ByteCwd:          true,
		SupportedOptions: []string{providercontract.OptionInteractive, providercontract.OptionContinuation, providercontract.OptionEffort, providercontract.OptionModel},
		Continuation:     providercontract.ContinuationNative,
		ReadOnly:         providercontract.ReadOnlyCapability{Supported: true, Mechanism: providercontract.ReadOnlyNativeSandbox, Containment: providercontract.ReadOnlyProviderOwned},
		Runtime:          cxruntime.RuntimeRequirements(),
		Discoverable:     true,
	}
}

// Registration returns Codex's explicit catalog entry. The interpreter
// describes the output contract; it does not qualify a particular CLI build.
func Registration() commonprovider.Registration {
	return commonprovider.Registration{
		Description:      Description(),
		Prepare:          PrepareCandidate,
		PrepareExisting:  PrepareExistingCandidate,
		PrepareSuccessor: PrepareSuccessorCandidate,
		Display:          cxdisplay.ForTask,
		Interpreters: []predicate.Interpreter{
			cxstream.NewInterpreter(cxcontract.Mode), cxstream.NewInterpreter(cxcontract.WorkspaceWriteMode), cxstream.NewInterpreter(cxcontract.UnrestrictedMode),
			cxstream.NewHistoricalV4Interpreter(cxcontract.Mode), cxstream.NewHistoricalV4Interpreter(cxcontract.WorkspaceWriteMode), cxstream.NewHistoricalV4Interpreter(cxcontract.UnrestrictedMode),
			cxstream.NewHistoricalV3Interpreter(cxcontract.Mode), cxstream.NewHistoricalV3Interpreter(cxcontract.WorkspaceWriteMode),
			cxstream.NewHistoricalCurrentInterpreter(cxcontract.Mode), cxstream.NewHistoricalCurrentInterpreter(cxcontract.WorkspaceWriteMode),
			cxstream.NewHistoricalRuntimeInterpreter(cxcontract.Mode), cxstream.NewHistoricalRuntimeInterpreter(cxcontract.WorkspaceWriteMode),
			cxstream.NewLegacyInterpreter(),
			cxinteraction.NewInterpreter(cxcontract.Mode), cxinteraction.NewInterpreter(cxcontract.WorkspaceWriteMode), cxinteraction.NewInterpreter(cxcontract.UnrestrictedMode),
			cxinteraction.NewTolerantInterpreter(cxcontract.Mode), cxinteraction.NewTolerantInterpreter(cxcontract.WorkspaceWriteMode), cxinteraction.NewTolerantInterpreter(cxcontract.UnrestrictedMode),
			cxinteraction.NewStrictInterpreter(cxcontract.Mode), cxinteraction.NewStrictInterpreter(cxcontract.WorkspaceWriteMode),
			cxinteraction.NewHistoricalInterpreter(cxcontract.Mode), cxinteraction.NewHistoricalInterpreter(cxcontract.WorkspaceWriteMode),
		},
	}
}

// ReviewDescription returns Codex's explicit read-only review capability.
func ReviewDescription() providercontract.Description {
	return providercontract.Description{
		ByteCwd:          true,
		ID:               cxcontract.ReviewProvider,
		SupportedModes:   []string{cxcontract.Mode},
		SupportedOptions: []string{providercontract.OptionEffort, providercontract.OptionModel, providercontract.OptionReviewTarget},
		RequiredOptions:  []string{providercontract.OptionReviewTarget},
		Continuation:     providercontract.ContinuationUnsupported,
		ReadOnly:         providercontract.ReadOnlyCapability{Supported: true, Mechanism: providercontract.ReadOnlyNativeSandbox, Containment: providercontract.ReadOnlyProviderOwned},
		Runtime:          cxruntime.ReviewRuntimeRequirementsForRequest(taskspec.TaskRecord{}),
		Discoverable:     true,
	}
}

// ReviewRegistration returns the bounded Codex review operation. It shares
// executable discovery and the supervisor lifecycle with codex:exec while
// retaining a distinct request and output predicate identity.
func ReviewRegistration() commonprovider.Registration {
	return commonprovider.Registration{
		Description:     ReviewDescription(),
		Prepare:         PrepareReviewCandidate,
		PrepareExisting: PrepareExistingReviewCandidate,
		Display:         cxdisplay.ForTask,
		Interpreters:    []predicate.Interpreter{cxstream.NewReviewInterpreter()},
	}
}
