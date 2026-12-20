package filecopy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/barrier"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/transferfault"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/stream"
)

func writePartial(ctx context.Context, destination *os.Root, partial string, entry manifest.Entry, input io.Reader) error {
	mode := os.FileMode(0o644)
	if entry.Executable {
		mode = 0o755
	}
	output, err := destination.OpenFile(partial, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	digest := sha256.New()
	count, copyErr := stream.Copy(ctx, io.MultiWriter(output, digest), io.LimitReader(input, entry.Size))
	if copyErr == nil {
		var extra [1]byte
		n, readErr := io.ReadFull(input, extra[:])
		if n > 0 {
			copyErr = transferfault.InvalidSource("changed", fmt.Errorf("%w: source grew during capture %q", transferfault.ErrConflict, entry.Path))
		} else if readErr != nil && !errors.Is(readErr, io.EOF) {
			copyErr = readErr
		}
	}
	if copyErr == nil && (count != entry.Size || hex.EncodeToString(digest.Sum(nil)) != entry.SHA256) {
		copyErr = transferfault.InvalidSource("changed", fmt.Errorf("%w: source changed during capture %q", transferfault.ErrConflict, entry.Path))
	}
	if copyErr == nil {
		copyErr = output.Chmod(mode)
	}
	if copyErr == nil {
		copyErr = barrier.File(output)
	}
	return errors.Join(copyErr, transferfault.CaptureIO(output.Close()))
}
