// Package claude contains the bounded Claude print adapter.
package claude

import (
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	cldisplay "github.com/hishamkaram/delegation-layer/internal/provider/claude/display"
	clruntime "github.com/hishamkaram/delegation-layer/internal/provider/claude/runtime"
	clstream "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

// Description returns Claude's static request capabilities. Runtime
// availability and flag compatibility are checked when a task is prepared.
func Description() providercontract.Description {
	return providercontract.Description{
		ByteCwd:            true,
		ID:                 clcontract.Provider,
		DefaultInteractive: true,
		Interaction:        taskinteraction.InteractionCapabilities{SupportedModes: []string{clcontract.Mode, clcontract.WorkspaceWriteMode}, Clarification: true, Steering: true},
		SupportedModes:     []string{clcontract.Mode, clcontract.WorkspaceWriteMode},
		SupportedOptions:   []string{providercontract.OptionInteractive, providercontract.OptionContinuation, providercontract.OptionEffort, providercontract.OptionModel},
		Continuation:       providercontract.ContinuationNative,
		ReadOnly:           providercontract.ReadOnlyCapability{Supported: true, Mechanism: providercontract.ReadOnlyNativePlan, Containment: providercontract.ReadOnlyProviderOwned},
		Runtime:            clruntime.RuntimeRequirements(),
		Discoverable:       true,
	}
}

// Registration returns Claude's explicit catalog entry. The interpreter
// describes the stream contract; it does not qualify a particular CLI build.
func Registration() commonprovider.Registration {
	return commonprovider.Registration{
		Description:      Description(),
		Prepare:          PrepareCandidate,
		PrepareExisting:  PrepareExistingCandidate,
		PrepareSuccessor: PrepareSuccessorCandidate,
		Display:          cldisplay.ForTask,
		Interpreters:     clstream.Interpreters(),
	}
}
