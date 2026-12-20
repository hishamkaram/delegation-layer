package probe

import (
	"encoding/json"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/inspection/probe/internal/budget"
	"github.com/hishamkaram/delegation-layer/internal/inspection/probe/internal/probefault"
	"github.com/hishamkaram/delegation-layer/internal/inspection/probe/internal/projection"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
)

// Inspect performs the compiled native read and optional policy GET within an
// already-supervised scope. Callers must own the operation's durable permit.
// The scope supplies the existing deadline and final timing gate; no process,
// stop capability, or sensitive output crosses into the provider adapter.
func Inspect(scope execution.PreflightScope, definition providerinspection.InspectionDefinition) (json.RawMessage, error) {
	definition, _, err := definition.Snapshot()
	if err != nil {
		return nil, probefault.ErrNative
	}
	if scope.Authorize() != nil {
		return nil, probefault.ErrNative
	}
	if definition.Models != nil {
		return inspectModels(scope, definition)
	}
	var runtimeFacts *providerfacts.RuntimeFacts
	if definition.Runtime != nil {
		facts, runtimeErr := InspectRuntime(scope, *definition.Runtime, definition.OutputLimit)
		if runtimeErr != nil {
			return nil, runtimeErr
		}
		runtimeFacts = &facts
	}
	nativeEnabled := len(definition.Arguments) > 0 || definition.Project != nil || definition.Remote != nil
	var nativeFacts json.RawMessage
	if nativeEnabled {
		native, nativeErr := runNative(scope, definition, nativeHooks{prepareEnvironment: scope.PrepareEnvironment})
		if nativeErr != nil {
			return nil, nativeErr
		}
		defer clear(native)
		projectionCtx, cancelProjection := budget.ForProjection(scope.Context())
		defer cancelProjection()
		nativeFacts, err = projection.Run(projectionCtx, definition, native)
		if err != nil {
			return nil, err
		}
	}
	if scope.Authorize() != nil {
		return nil, probefault.ErrNative
	}
	return projection.Encode(definition, runtimeFacts, nativeFacts)
}
