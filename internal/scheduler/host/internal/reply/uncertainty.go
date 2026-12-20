package reply

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"syscall"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func LostOnly(err error) bool {
	return prooferr.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, io.EOF) || errors.Is(cause, net.ErrClosed) || errors.Is(cause, os.ErrClosed) || errors.Is(cause, os.ErrDeadlineExceeded) || errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) || errors.Is(cause, syscall.ECONNRESET) || errors.Is(cause, syscall.EPIPE)
	})
}

func Pending(err error) error {
	if LostOnly(err) || Disconnected(err) {
		return protocol.ErrPending
	}
	return errors.Join(protocol.ErrPending, err)
}

func Disconnected(err error) bool {
	return prooferr.AllErrorCauses(err, func(cause error) bool {
		return task.RecordAbsent(cause) || errors.Is(cause, syscall.ECONNREFUSED)
	})
}
