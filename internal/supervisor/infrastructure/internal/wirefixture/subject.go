package wirefixture

import (
	"strings"

	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
)

func PreparationSubject(action ownerframe.OwnerAction) ownerframe.OwnerRequest {
	r := OwnerRequestFixture()
	r.Action = action
	r.Context = infralaunch.LaunchContextReference{SHA256: OwnerWireDigest}
	switch action {
	case ownerframe.OwnerRecoverSaved, ownerframe.OwnerPrepareContinuation:
		r.Source = infrabinding.SavedBindingSource{RootID: r.RootID, Kind: infrabinding.SavedBindingTaskMetadata, OwnerID: strings.Repeat("b", 32), BindingSHA256: strings.Repeat("c", 64)}
	case ownerframe.OwnerEnsureOwn, ownerframe.OwnerMigrateOwn, ownerframe.OwnerRuntimeRestartPreflight:
	case ownerframe.OwnerRuntimeRestart:
		r.RestartFrom = r.Owner
	case ownerframe.OwnerEnsureOther:
		r.Target = infraorigin.Record{Root: "/other", RootID: strings.Repeat("b", 32)}

	case ownerframe.OwnerStatus:
		r.Context = infralaunch.LaunchContextReference{}
	}
	return r
}
