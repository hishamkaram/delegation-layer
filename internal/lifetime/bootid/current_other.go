//go:build !linux && !darwin

package bootid

import "github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"

// Current is unavailable on unsupported hosts.
func Current() (string, error) {
	return "", scopeerr.ErrUnsupported
}
