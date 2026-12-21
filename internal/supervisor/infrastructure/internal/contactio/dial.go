package contactio

import (
	"context"
	"errors"
	"net"
	"os"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// A successful dial transfers exactly one connection to the caller.
func Dial(ctx context.Context, path string) (*net.UnixConn, error) {
	deadline, finite := ctx.Deadline()
	if !finite {
		return nil, os.ErrInvalid
	}
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, err
	}
	unixConnection, ok := connection.(*net.UnixConn)
	if !ok {
		return nil, prooferr.Classify(infraorigin.ErrIdentity, connection.Close())
	}
	if err = unixConnection.SetDeadline(deadline); err != nil {
		return nil, errors.Join(err, unixConnection.Close())
	}
	return unixConnection, nil
}
