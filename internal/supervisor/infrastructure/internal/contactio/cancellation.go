package contactio

import (
	"context"
	"net"
	"time"
)

// Cancellation wakes blocked socket I/O. The caller stops or joins the callback
// before closing its connection; the callback owns no store, lock or borrowed pin.
func WatchCancellation(ctx context.Context, connection *net.UnixConn) func() error {
	done := make(chan struct{})
	var wakeErr error
	stop := context.AfterFunc(ctx, func() { wakeErr = connection.SetDeadline(time.Now()); close(done) })
	return func() error {
		if !stop() {
			<-done
		}
		return wakeErr
	}
}
