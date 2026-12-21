package wirefixture

import (
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func InitialOperation(rootID string, kind infrastartup.InitialOperationKind) infrastartup.InitialOperation {
	operation := infrastartup.InitialOperation{Kind: kind}.Normalized()
	switch kind {
	case infrastartup.InitialRecoverSaved, infrastartup.InitialPrepareContinuation:
		operation.Source = infrabinding.SavedBindingSource{RootID: rootID, Kind: infrabinding.SavedBindingTaskMetadata, OwnerID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", BindingSHA256: OwnerWireDigest}
	case infrastartup.InitialRuntimeRestart:
		operation.RestartFrom = infrastartup.StartupReference{Sequence: 1, Epoch: rootID, IntentSHA256: OwnerWireDigest}
	case "", infrastartup.InitialEnsureOwn, infrastartup.InitialMigrateOwn, infrastartup.InitialUpgradePreflight:
	}
	return operation
}
