package generationphase

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
)

func (facts Facts) InitialBootstrapEligible(bootstrap bootstraprecord.Record, publishing, historyFound bool) bool {
	if bootstrap.Restart != nil || bootstrap.RuntimeRestart != nil || bootstrap.DrainV1 != nil {
		return false
	}
	return !facts.PublishedFound && !facts.IdentityFound && !facts.MigrationPresent &&
		!facts.AliasPresent && !facts.AliasPublishing && !publishing && !historyFound
}
