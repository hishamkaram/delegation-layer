package transactionread

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/contextread"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// LaunchContext reads a launch context inside this transaction. A redacted
// context-only interruption rests on none of the records it read, so it
// survives a failed final proof beside the uncertain durability; any other
// failure is an evidence fault about those records and is withheld.
func (r Reader) LaunchContext(ctx context.Context, reference infralaunch.LaunchContextReference, pin taskdir.RootPin) (infralaunch.LaunchContext, error) {
	record, err := contextread.ReadContextRecords(ctx, r, reference, pin)
	return record, r.tx.IndependentNative(err)
}

func (r Reader) Manifest(ctx context.Context, name string) (infralaunch.Manifest, error) {
	var record infralaunch.Manifest
	if err := ctx.Err(); err != nil {
		return record, err
	}
	err := r.tx.Read(name, &record)
	return record, err
}

func (r Reader) Chunk(ctx context.Context, name string) (infralaunch.Chunk, error) {
	var record infralaunch.Chunk
	if err := ctx.Err(); err != nil {
		return record, err
	}
	err := r.tx.Read(name, &record)
	return record, err
}
