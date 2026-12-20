//go:build !linux && !darwin

package endpointpeer

import (
	"context"
	"errors"
)

// ErrUnsupported keeps the execution target unknown where
// endpoint peer credentials have no natively verified primitive.
var ErrUnsupported = errors.New("private supervisor endpoint peer identity is unsupported on this platform")

func Observe(ctx context.Context, _ string) (Peer, error) {
	if ctx == nil {
		return Peer{}, context.Canceled
	}
	return Peer{}, ErrUnsupported
}
