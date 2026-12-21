package startupfixture

import (
	"testing"

	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/bindingfixture"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func InitialOperationFixtures(t *testing.T, rootID string) []infrastartup.InitialOperation {
	t.Helper()
	operations := []infrastartup.InitialOperation{{}, {Kind: infrastartup.InitialEnsureOwn}, {Kind: infrastartup.InitialMigrateOwn}}
	for _, kind := range []infrabinding.SavedBindingKind{infrabinding.SavedBindingTaskMetadata, infrabinding.SavedBindingTaskSubmission, infrabinding.SavedBindingTaskStop, infrabinding.SavedBindingWorkspaceRequest} {
		source, _ := bindingfixture.SavedBindingSourceFixture(t, kind)
		source.RootID = rootID
		operations = append(operations, infrastartup.InitialOperation{Kind: infrastartup.InitialRecoverSaved, Source: source})
		if kind == infrabinding.SavedBindingTaskMetadata {
			operations = append(operations, infrastartup.InitialOperation{Kind: infrastartup.InitialPrepareContinuation, Source: source})
		}
	}
	return operations
}
