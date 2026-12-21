package placementfixture

import (
	"strings"

	lifetimeplacement "github.com/hishamkaram/delegation-layer/internal/task/lifetime/placement"
)

func Valid() *lifetimeplacement.LifetimeCustodyPlacement {
	return &lifetimeplacement.LifetimeCustodyPlacement{
		Version:  lifetimeplacement.LifetimeCustodyPlacementVersion,
		PoolRoot: "/var/lib/delegate/pool",
		PoolID:   strings.Repeat("ab", 32),
	}
}
