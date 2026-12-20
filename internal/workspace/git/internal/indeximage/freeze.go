package indeximage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
)

// Freeze copies the real index, opened once, into the capture's
// read-only observed image. Git replaces its index by atomic rename, so the
// copy is one complete index version; a split index still resolves its shared
// file from the repository. The bytes are copied opaquely, never parsed. An
// absent index stays absent, because native Git reads a missing index file as
// an empty index. Any open, read, write or sync failure fails the capture.
func Freeze(ctx context.Context, adminDir, observed string) (result error) {
	live, err := os.Open(filepath.Join(adminDir, "index"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open real Git index: %w", err)
	}
	defer func() { result = errors.Join(result, live.Close()) }()
	if info, statErr := live.Stat(); statErr != nil || !info.Mode().IsRegular() {
		return errors.Join(gitrepo.ErrIdentityMismatch, errors.New("real Git index is not a regular file"), statErr)
	}
	image, err := os.OpenFile(observed, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create observed Git index image: %w", err)
	}
	defer func() { result = errors.Join(result, image.Close()) }()
	if _, err = io.Copy(image, contextReader{ctx: ctx, reader: live}); err != nil {
		return fmt.Errorf("copy real Git index: %w", err)
	}
	if err = image.Sync(); err != nil {
		return fmt.Errorf("sync observed Git index image: %w", err)
	}
	return nil
}

// contextReader stops a bulk copy once its context ends.
type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(data []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(data)
}
