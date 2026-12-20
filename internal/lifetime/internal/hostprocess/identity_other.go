//go:build !linux && !darwin

package hostprocess

import (
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

// Live reports the start token of a live process.
func Live(int) (bool, string, error) {
	return false, "", scopeerr.ErrUnsupported
}

func Started(int) (bool, string, error) {
	return false, "", scopeerr.ErrUnsupported
}
