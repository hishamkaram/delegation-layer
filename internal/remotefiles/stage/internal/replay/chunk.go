package replay

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/transferfault"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/opened"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/stage/internal/objectpath"
)

// Lost chunk acknowledgments may replay the exact immutable range. A matching
// already-durable prefix is acknowledged without rewriting any bytes.
func Verify(ctx context.Context, root *os.Root, entry manifest.Entry, offset, current int64, data []byte) (resultErr error) {
	if current < offset+int64(len(data)) {
		return fmt.Errorf("%w: offset is %d, requested %d", transferfault.ErrConflict, current, offset)
	}
	partial, complete := objectpath.Names(entry)
	name := partial
	if _, err := root.Lstat(complete); err == nil {
		name = complete
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	file, err := opened.OpenRegular(root, name)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
	if err = ctx.Err(); err != nil {
		return err
	}
	buffer := make([]byte, len(data))
	if _, err = file.ReadAt(buffer, offset); err != nil {
		return err
	}
	if !bytes.Equal(data, buffer) {
		return fmt.Errorf("%w: replayed chunk bytes differ", transferfault.ErrConflict)
	}
	return nil
}
