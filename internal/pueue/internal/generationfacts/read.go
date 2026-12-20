package generationfacts

import (
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationphase"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoveryconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func Load(stateRoot string) (generationphase.Facts, error) {
	var facts generationphase.Facts
	if !filepath.IsAbs(stateRoot) || filepath.Clean(stateRoot) != stateRoot {
		return facts, protocol.ErrConfiguration
	}
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	facts.Published, facts.PublishedFound, facts.PublishedErr = bindingrecord.Read(stateRoot)
	facts.Migration, facts.MigrationPresent, facts.MigrationErr = migrationjournal.Read(base)
	facts.Alias, facts.AliasPresent, facts.AliasErr = recoveryconfig.ReadAlias(stateRoot)
	facts.AliasPublishing, facts.AliasPublicationErr = recoveryconfig.ObservationConflict(stateRoot, facts.AliasPresent)
	bootstrap, bootstrapFound, bootstrapErr := bootstraprecord.Read(stateRoot)
	facts.RuntimeRestartPending = bootstraprecord.RuntimePending(bootstrap)
	facts.Drain = bootstrap.DrainV1
	bootstrapPending := bootstrapFound && (bootstrap.RuntimeRestart == nil || facts.RuntimeRestartPending)
	_, publishing, publicationErr := identityrecord.ReadPublication(stateRoot)
	facts.IdentityPublicationReadErr = publicationErr
	facts.Settled = !bootstrapPending && !publishing
	facts.TransitionErr = bootstrapErr
	if bootstrapErr == nil && !bootstrapPending {
		facts.TransitionErr = publicationErr
	}
	facts.Identity, facts.IdentityFound, facts.IdentityErr = identityrecord.ReadDaemon(base)
	return facts, nil
}
