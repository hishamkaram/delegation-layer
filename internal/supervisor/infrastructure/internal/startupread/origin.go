package startupread

import (
	"context"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskrootbinding "github.com/hishamkaram/delegation-layer/internal/task/rootbinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func FindOrigin(ctx context.Context, reader OwnerReader, pin taskdir.RootPin, expectedToken string) (coordinates taskrootbinding.RootContextCoordinates, found bool, resultErr error) {
	names, err := reader.Names(ctx)
	if task.RecordAbsent(err) {
		return coordinates, false, nil
	}
	if err != nil {
		return coordinates, false, err
	}
	for _, name := range names {
		if !strings.HasPrefix(name, "intent-") {
			continue
		}
		candidate, token, err := readHistoricalRootContext(ctx, reader, pin, name)
		if err != nil {
			return coordinates, false, err
		}
		if token != expectedToken {
			continue
		}
		if found && coordinates != candidate {
			return coordinates, false, task.ErrEvidenceFault
		}
		coordinates, found = candidate, true
	}
	return coordinates, found, ctx.Err()
}

func readHistoricalRootContext(ctx context.Context, reader OwnerReader, pin taskdir.RootPin, name string) (coordinates taskrootbinding.RootContextCoordinates, token string, resultErr error) {
	sequence, err := recordpath.IntentSequence(name)
	if err != nil {
		return coordinates, "", err
	}
	intent, err := ReadPinnedIntent(ctx, reader, pin, sequence)
	if err != nil {
		return coordinates, "", recordpath.EvidenceFault(err)
	}
	coordinates = taskrootbinding.RootContextCoordinates{Device: intent.Inputs.RootDevice, Inode: intent.Inputs.RootInode}
	token, err = taskrootbinding.ConnectorRootToken(pin.RootID(), coordinates)
	return coordinates, token, err
}
