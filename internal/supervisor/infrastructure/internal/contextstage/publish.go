// Package contextstage orders publication of a pinned launch context.
package contextstage

import (
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Publish binds a manifest to the selected root, publishes all its dependencies
// tail first, then publishes the manifest. The caller owns every guarded write.
func Publish(record infralaunch.LaunchContext, pin taskdir.RootPin,
	publishChunk func(string, infralaunch.Chunk) error, publishManifest func(string, infralaunch.Manifest) (bool, error),
) (infralaunch.LaunchContextReference, bool, error) {
	var zero infralaunch.LaunchContextReference
	manifest, chunks, err := infralaunch.EncodeLaunchContext(record)
	if err != nil {
		return zero, false, err
	}
	if manifest.Root != pin.Root() || manifest.RootID != pin.RootID() {
		return zero, false, infraorigin.ErrIdentity
	}
	digest, err := infraprotocol.Digest(controlrecord.MarshalCanonical(manifest))
	if err != nil {
		return zero, false, err
	}
	reference := infralaunch.LaunchContextReference{SHA256: digest}
	if err = publishChunks(chunks, publishChunk); err != nil {
		return zero, false, err
	}
	name, err := recordpath.ContextName(reference)
	if err != nil {
		return zero, false, err
	}
	created, err := publishManifest(name, manifest)
	if err != nil {
		return zero, false, err
	}
	return reference, created, nil
}

// Called inside the journal borrow. Tail-first publication makes every
// published link point to content already verified by the canonical writer.
func publishChunks(chunks []infralaunch.Chunk, publish func(string, infralaunch.Chunk) error) error {
	for index := len(chunks) - 1; index >= 0; index-- {
		chunk := chunks[index]
		digest, err := infraprotocol.Digest(controlrecord.MarshalCanonical(chunk))
		if err != nil {
			return err
		}
		name, err := recordpath.ContextChunkName(digest)
		if err != nil {
			return err
		}
		if err = publish(name, chunk); err != nil {
			return err
		}
	}
	return nil
}
