package originintent

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/dispatch"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/internal/peer"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/internal/replay"
	"github.com/hishamkaram/delegation-layer/internal/remote"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/sshconfig"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Request struct {
	dispatch.Input
	Command         string
	OutputDirectory string
}

func Resolve(ctx context.Context, a Request, store *taskdir.Store, id string, reference *remote.Reference, environment []string) (remoteprotocol.Intent, error) {
	if a.Command == "dispatch" {
		configuration, err := peer.Load(a.SSHConfig)
		if err != nil {
			return remoteprotocol.Intent{}, err
		}
		return prepareRemoteReference(ctx, a.Input, store, id, configuration, reference, environment)
	}
	// These report: they neither prove the intent nor fail on its proof.
	// collect --out writes local files owned through the intent, so it acts.
	reporting := a.Command == "status" || a.Command == "events" || (a.Command == "collect" && a.OutputDirectory == "")
	if reporting {
		return reference.ObserveIntent(ctx)
	}
	return reference.Intent(ctx)
}

// prepareRemoteReference returns the recorded intent, proven durable, after
// saving it for a first dispatch or validating a replay against it.
func prepareRemoteReference(ctx context.Context, a dispatch.Input, store *taskdir.Store, id string, configuration *sshconfig.Config, reference *remote.Reference, environment []string) (remoteprotocol.Intent, error) {
	intent, err := reference.Intent(ctx)
	// Only a recorded absence starts a fresh preparation. A failed proof of an
	// existing intent can carry ENOENT among its causes and is returned.
	if task.RecordAbsent(err) {
		candidate, brief, prepareErr := dispatch.Prepare(ctx, a, store, id, configuration, environment)
		if prepareErr != nil {
			return remoteprotocol.Intent{}, prepareErr
		}
		if err = reference.SaveIntent(ctx, candidate, brief); err != nil {
			return remoteprotocol.Intent{}, err
		}
		return reference.Intent(ctx)
	}
	if err != nil {
		return remoteprotocol.Intent{}, err
	}
	return intent, replay.Validate(ctx, a, intent)
}
