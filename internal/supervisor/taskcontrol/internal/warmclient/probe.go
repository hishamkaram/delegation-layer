package warmclient

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/legacyref"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// A missing or historical copied pair defers the exact warm probe. Saved-task
// observation validates installed transport selection under its shared lease.
func Probe(ctx context.Context, store *taskdir.Store, options pueue.Options) (*pueue.Client, error) {
	published, found, err := bindingrecord.Read(store.Root)
	if err != nil {
		return nil, err
	}
	if found {
		if legacyref.IsLegacyStateSupervisorClient(store.Root, published) {
			return nil, nil
		}
		missing, missingErr := pueue.PrivateSupervisorPairMissing(published)
		if missingErr != nil || missing {
			return nil, missingErr
		}
	}
	return privateadmission.ProbePrivateAdmissionSupervisor(ctx, store, "", "", options)
}
