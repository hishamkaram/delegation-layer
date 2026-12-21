//go:build !linux && !darwin

package stimulus

import (
	"os"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

func Await(*os.File) error { return scopeerr.ErrUnsupported }

func StopSelf() error { return scopeerr.ErrUnsupported }
