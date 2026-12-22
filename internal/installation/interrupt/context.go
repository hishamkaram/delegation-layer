// Package interrupt distinguishes an explicit terminal interrupt from other
// reasons a foreground service can lose its session during an upgrade.
package interrupt

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"
)

// ErrRequested is the cancellation cause for Ctrl-C alone.
var ErrRequested = errors.New("foreground stop requested")

// ErrTerminated identifies a hangup or termination without inferring user intent.
var ErrTerminated = errors.New("foreground session terminated")

func Requested(ctx context.Context) bool {
	return errors.Is(context.Cause(ctx), ErrRequested)
}

// Notify keeps signal registration and the receiving goroutine under the
// command's lifetime. Termination and hangup do not imply a manual opt-out.
func Notify(parent context.Context) (context.Context, context.CancelFunc) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	ctx, stop := observe(parent, signals)
	return ctx, func() {
		signal.Stop(signals)
		stop()
	}
}

func observe(parent context.Context, signals <-chan os.Signal) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancelCause(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case received := <-signals:
			if received == os.Interrupt {
				cancel(ErrRequested)
			} else {
				cancel(ErrTerminated)
			}
		case <-ctx.Done():
		}
	}()
	return ctx, func() {
		cancel(nil)
		<-done
	}
}
