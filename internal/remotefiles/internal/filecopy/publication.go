package filecopy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/description"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/publication"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/transferfault"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
)

// Publish writes a private partial and publishes a verified no-replace link.
// The caller's journal transaction serializes recovery of the owned partial.
func Publish(ctx context.Context, destination *os.Root, entry manifest.Entry, input io.Reader, publisher publication.Publisher) error {
	if err := MkdirParents(destination, entry.Path); err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(entry.Path))
	partial := ".delegate-" + hex.EncodeToString(sum[:]) + ".part"
	if _, err := destination.Lstat(entry.Path); err == nil {
		err = publisher.Recover(destination, partial, entry.Path, func(file *os.File) error {
			return verifyDestination(ctx, file, entry)
		})
		return transferfault.CaptureIO(err)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := discardUnpublished(destination, partial, publisher); err != nil {
		return err
	}
	if err := writePartial(ctx, destination, partial, entry, input); err != nil {
		return err
	}
	return publisher.Link(destination, partial, entry.Path)
}

// The serialized copy has no winner. Only its own unfinished stage may be discarded.
func discardUnpublished(root *os.Root, partial string, publisher publication.Publisher) error {
	old, err := root.Lstat(partial)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !old.Mode().IsRegular() {
		return fmt.Errorf("capture partial must be regular")
	}
	if err := root.Remove(partial); err != nil {
		return err
	}
	return publisher.SyncDirectory(root, ".")
}

func verifyDestination(ctx context.Context, file *os.File, entry manifest.Entry) error {
	actual, err := description.DescribeOpened(ctx, file, entry.Path, manifest.MaxFileBytes, nil)
	if err != nil {
		return err
	}
	if actual.Size != entry.Size || actual.SHA256 != entry.SHA256 || actual.Executable != entry.Executable {
		return fmt.Errorf("%w: destination %q", transferfault.ErrConflict, entry.Path)
	}
	return nil
}
