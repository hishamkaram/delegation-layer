package pathstate

import (
	"errors"
	"io/fs"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// OnlyMissing checks every leaf, so a joined close/storage fault is retained.
func OnlyMissing(err error) bool {
	return prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, fs.ErrNotExist) })
}
