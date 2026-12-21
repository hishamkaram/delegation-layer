package stage

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/filecopy"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/opened"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/stage/internal/content"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/stage/internal/objectpath"
)

// Materialize copies committed input bytes into an empty execution directory.
// The caller publishes the directory atomically only after success. It never
// links source bytes into the writable execution copy.
func (s *Stage) Materialize(ctx context.Context, destination *os.Root) error {
	for _, entry := range s.manifest.Entries {
		_, complete := objectpath.Names(entry)
		if err := content.Verify(ctx, s.root, entry, complete); err != nil {
			return err
		}
		if err := filecopy.MkdirParents(destination, entry.Path); err != nil {
			return err
		}
		source, err := opened.OpenRegular(s.root, complete)
		if err != nil {
			return err
		}
		writeErr := filecopy.Publish(ctx, destination, entry, source, s.publisher)
		if err = errors.Join(writeErr, source.Close()); err != nil {
			return err
		}
	}
	return s.publisher.SyncDirectory(destination, ".")
}
