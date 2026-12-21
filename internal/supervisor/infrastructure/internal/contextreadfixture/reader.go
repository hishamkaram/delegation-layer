package contextreadfixture

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/contextread"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
)

type Cancelling struct {
	reader contextread.Reader
	cancel context.CancelFunc
	chunks int
}

func (r *Cancelling) Manifest(ctx context.Context, name string) (infralaunch.Manifest, error) {
	return r.reader.Manifest(ctx, name)
}

func (r *Cancelling) Chunk(ctx context.Context, name string) (infralaunch.Chunk, error) {
	r.chunks++
	record, err := r.reader.Chunk(ctx, name)
	if r.chunks == 1 && err == nil {
		r.cancel()
	}
	return record, err
}

func CancelAfterFirst(reader contextread.Reader, cancel context.CancelFunc) *Cancelling {
	return &Cancelling{reader: reader, cancel: cancel}
}
func (r *Cancelling) Reads() int { return r.chunks }

type ManifestOnlyReader struct {
	record     infralaunch.Manifest
	chunkReads int
}

func (r *ManifestOnlyReader) Manifest(context.Context, string) (infralaunch.Manifest, error) {
	return r.record, nil
}

func (r *ManifestOnlyReader) Chunk(context.Context, string) (infralaunch.Chunk, error) {
	r.chunkReads++
	return infralaunch.Chunk{}, infraorigin.ErrIdentity
}

func ManifestOnly(record infralaunch.Manifest) *ManifestOnlyReader {
	return &ManifestOnlyReader{record: record}
}
func (r *ManifestOnlyReader) Reads() int { return r.chunkReads }
