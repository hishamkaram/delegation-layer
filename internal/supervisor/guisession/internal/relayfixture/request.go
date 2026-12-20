package relayfixture

import (
	"strings"

	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

const RootID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func Context() infralaunch.LaunchContextReference {
	return infralaunch.LaunchContextReference{SHA256: strings.Repeat("b", 64)}
}

func Owner() infrapreparation.EstablishedOwner {
	return infrapreparation.EstablishedOwner{
		Owner:            infrastartup.StartupReference{Sequence: 3, Epoch: strings.Repeat("c", 32), IntentSHA256: strings.Repeat("d", 64)},
		InitialResultFor: infrastartup.StartupReference{Sequence: 3, Epoch: strings.Repeat("c", 32), IntentSHA256: strings.Repeat("d", 64)},
	}
}
