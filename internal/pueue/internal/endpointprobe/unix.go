package endpointprobe

import (
	"context"
	"errors"
	"net"
	"os"
	"syscall"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func SocketPath(endpoint string) (string, error) {
	path, invalid := migration.UnixSocketPath(endpoint)
	if invalid == nil {
		return path, nil
	}
	return "", migration.DaemonIdentityError(invalid)
}

func Probe(ctx context.Context, path string) (unavailable, refused bool, resultErr error) {
	connection, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
	if err == nil {
		if closeErr := connection.Close(); closeErr != nil {
			return false, false, prooferr.Classify(protocol.ErrBinding, closeErr)
		}
		return false, false, nil
	}
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		return true, false, nil
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		// The socket inode still exists. It may belong to a daemon that is
		// starting or shutting down, so only a later probe can prove absence.
		return false, true, nil
	}
	if privateDialEndedByCaller(ctx, err) {
		// The caller's own cancellation or deadline ended the dial. That says
		// nothing about the binding, so the dial error keeps its own identity.
		return false, false, err
	}
	return false, false, prooferr.Classify(protocol.ErrBinding, err)
}

// privateDialEndedByCaller reports whether a dial error is the caller's own
// termination. The dialer also detects a passed caller deadline on its own,
// from the deadline and the clock, so the dial can report that deadline before
// the caller's context records it; a passed caller deadline therefore also
// matches.
func privateDialEndedByCaller(ctx context.Context, err error) bool {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return errors.Is(err, ctxErr)
	}
	deadline, bounded := ctx.Deadline()
	return bounded && !time.Now().Before(deadline) && errors.Is(err, context.DeadlineExceeded)
}
