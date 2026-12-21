package content

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/transferfault"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/opened"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/stream"
)

func Verify(ctx context.Context, root *os.Root, entry manifest.Entry, name string) (resultErr error) {
	f, err := opened.OpenRegular(root, name)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, f.Close()) }()
	return VerifyOpened(ctx, f, entry)
}

// VerifyOpened checks a borrowed regular file, including one held under both
// publication names during recovery.
func VerifyOpened(ctx context.Context, f *os.File, entry manifest.Entry) error {
	digest := sha256.New()
	n, err := stream.Copy(ctx, digest, io.LimitReader(f, entry.Size+1))
	if err != nil {
		return err
	}
	if n != entry.Size || hex.EncodeToString(digest.Sum(nil)) != entry.SHA256 {
		return fmt.Errorf("%w: length or digest mismatch for %q", transferfault.ErrConflict, entry.Path)
	}
	return nil
}
