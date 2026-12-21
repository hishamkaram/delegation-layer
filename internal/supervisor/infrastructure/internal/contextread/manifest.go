package contextread

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type passiveContextReader struct{ store *taskdir.ReadOnlyStore }

func (r passiveContextReader) Manifest(ctx context.Context, name string) (infralaunch.Manifest, error) {
	var record infralaunch.Manifest
	data, err := r.store.ReadInfrastructureRecordContext(ctx, name)
	if err != nil {
		return record, err
	}
	err = controlrecord.DecodeStrict(data, &record)
	return record, err
}

func (r passiveContextReader) Chunk(ctx context.Context, name string) (infralaunch.Chunk, error) {
	var record infralaunch.Chunk
	data, err := r.store.ReadInfrastructureRecordContext(ctx, name)
	if err != nil {
		return record, err
	}
	err = controlrecord.DecodeStrict(data, &record)
	return record, err
}

func ReadContextRecords(ctx context.Context, reader Reader, reference infralaunch.LaunchContextReference, pin taskdir.RootPin) (record infralaunch.LaunchContext, resultErr error) {
	defer func() {
		if resultErr != nil {
			record = infralaunch.LaunchContext{}
			if prooferr.ContextInterruptionOnly(resultErr) {
				resultErr = infralaunch.RedactRead(resultErr)
				return
			}
			resultErr = prooferr.Classify(task.ErrEvidenceFault, infralaunch.RedactRead(resultErr))
		}
	}()
	name, err := recordpath.ContextName(reference)
	if err != nil {
		return record, err
	}
	manifest, err := reader.Manifest(ctx, name)
	if err != nil {
		return record, err
	}
	if err = manifest.Validate(); err != nil {
		return record, err
	}
	digest, err := infraprotocol.Digest(controlrecord.MarshalCanonical(manifest))
	if err != nil {
		return record, err
	}
	if digest != reference.SHA256 || manifest.Root != pin.Root() || manifest.RootID != pin.RootID() {
		return record, infraorigin.ErrIdentity
	}
	total, err := manifest.PayloadBytes()
	if err != nil {
		return record, err
	}
	// Grow only from verified actual chunk bytes, never a declared aggregate.
	payload := []byte{}
	next := manifest.Head
	for remaining := infralaunch.ContextChunkCount(total); remaining > 0; remaining-- {
		chunk, readErr := readVerifiedContextChunk(ctx, reader, next, min(infralaunch.ContextChunkBytes, total-len(payload)), remaining == 1)
		if readErr != nil {
			return record, readErr
		}
		payload = append(payload, chunk.Data...)
		next = chunk.Next
	}

	if err = ctx.Err(); err != nil {
		return record, err
	}
	return infralaunch.DecodeContextPayload(manifest, payload)
}

func readVerifiedContextChunk(ctx context.Context, reader Reader, digest string, expected int, last bool) (infralaunch.Chunk, error) {
	var empty infralaunch.Chunk
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	name, err := recordpath.ContextChunkName(digest)
	if err != nil {
		return empty, err
	}
	chunk, err := reader.Chunk(ctx, name)
	if err != nil {
		return empty, err
	}
	actual, err := infraprotocol.Digest(controlrecord.MarshalCanonical(chunk))
	if err != nil {
		return empty, err
	}
	if chunk.Protocol != infraprotocol.RecordProtocolVersion || len(chunk.Data) != expected || actual != digest {
		return empty, infraorigin.ErrIdentity
	}
	if last {
		if chunk.Next != "" {
			return empty, infraorigin.ErrIdentity
		}
	} else if taskdigest.ValidateSHA256(chunk.Next) != nil {
		return empty, infraorigin.ErrIdentity
	}
	return chunk, nil
}
