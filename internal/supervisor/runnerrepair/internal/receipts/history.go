package receipts

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Only completed canonical repair receipts supply alternative old commands.
// Merely placing an executable in the state tree cannot authorize replacement.
// The caller edits queued commands on these paths, so the journal transaction
// proves every receipt it verified durable before the paths are returned.
func RecordedPaths(ctx context.Context, store *taskdir.Store) (_ []string, resultErr error) {
	directory, err := store.OpenRunnerRepairContext(ctx, false)
	if task.RecordAbsent(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, directory.Close()) }()
	paths, err := taskdir.ControlValue(func(fn func(*taskdir.ControlTransaction) error) error {
		return directory.WithLock(ctx, fn)
	}, func(tx *taskdir.ControlTransaction) ([]string, error) {
		return verifiedRepairRunnerPaths(ctx, store.Root, tx)
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(paths)
	return slices.Compact(paths), nil
}

func verifiedRepairRunnerPaths(ctx context.Context, root string, tx *taskdir.ControlTransaction) ([]string, error) {
	names, err := tx.RecordNames()
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(names))
	for _, name := range names {
		if !strings.HasPrefix(name, "r-") || !strings.HasSuffix(name, ".json") {
			continue
		}
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		var receipt Record
		if err = tx.Read(name, &receipt); err != nil {
			return nil, err
		}
		if err = validate(root, receipt); err != nil {
			return nil, err
		}
		data, marshalErr := controlrecord.MarshalCanonical(receipt)
		if marshalErr != nil {
			return nil, marshalErr
		}
		if name != "r-"+taskdigest.ComputeSHA256(data)[:48]+".json" {
			return nil, tx.Refuse(task.ErrEvidenceFault)
		}
		if err = tx.Verify(name, receipt); err != nil {
			return nil, err
		}
		paths = append(paths, receipt.RunnerExecutable)
	}
	return paths, nil
}
