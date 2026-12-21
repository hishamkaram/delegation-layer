package settlement

import (
	"context"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupread"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func RequirePredecessors(ctx context.Context, tx HistoryProof, reader startupread.OwnerReader, pin taskdir.RootPin, latest uint64) error {
	names, err := reader.Names(ctx)
	if err != nil {
		return err
	}
	sequences := []uint64{}
	for _, name := range names {
		if len(name) < 7 || name[:7] != "intent-" {
			continue
		}
		sequence, parseErr := recordpath.IntentSequence(name)
		if parseErr != nil {
			return tx.Refuse(parseErr)
		}
		sequences = append(sequences, sequence)
	}
	slices.Sort(sequences)
	if uint64(len(sequences)) != latest {
		return tx.Refuse(task.ErrEvidenceFault)
	}
	boot, err := tx.Native().CurrentBoot()
	if err != nil {
		return err
	}
	for index, sequence := range sequences {
		if sequence != uint64(index)+1 {
			return tx.Refuse(task.ErrEvidenceFault)
		}
		if sequence == latest {
			continue
		}
		if err = checkPriorSettlement(ctx, tx, reader, pin, sequence, boot); err != nil {
			return err
		}
	}
	return nil
}

func checkPriorSettlement(ctx context.Context, tx HistoryProof, reader startupread.OwnerReader, pin taskdir.RootPin, sequence uint64, boot string) error {
	intent, err := startupread.ReadPinnedIntent(ctx, reader, pin, sequence)
	if err != nil {
		return err
	}
	reference, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		return err
	}
	return ReobserveSettlement(ctx, tx, reader, pin, reference, boot)
}
