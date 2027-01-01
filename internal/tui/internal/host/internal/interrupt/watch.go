package interrupt

import (
	"os"
	"syscall"
	"time"
)

// Watch asks for an orderly end on the first signal. It forces the end on the
// next one, or once the grace period is over.
func Watch(signals <-chan os.Signal, done <-chan struct{}, joined chan<- os.Signal, ask func(force bool)) {
	// Only this watcher writes signal evidence. Run reads the final snapshot
	// after Stop has quiesced delivery and this goroutine has joined.
	var receivedSignal os.Signal
	defer func() { joined <- receivedSignal; close(joined) }()
	var grace *time.Timer
	var expiry <-chan time.Time
	defer func() {
		if grace != nil {
			grace.Stop()
		}
	}()
	for {
		select {
		case <-done:
			receivedSignal = drainStoppedSignals(signals, receivedSignal)
			return
		case received, open := <-signals:
			if !open {
				return
			}
			receivedSignal = received
			if grace != nil {
				ask(true)
				continue
			}
			ask(false)
			grace = time.NewTimer(30 * time.Second)
			expiry = grace.C
		case <-expiry:
			ask(true)
			expiry = nil
		}
	}
}

// Stop has quiesced delivery before done closes. Retain the last accepted
// notification even when the renderer ended before its watcher could select it.
func drainStoppedSignals(signals <-chan os.Signal, received os.Signal) os.Signal {
	for {
		select {
		case value, open := <-signals:
			if !open {
				return received
			}
			received = value
		default:
			return received
		}
	}
}

func ExitCode(value os.Signal) int {
	switch value {
	case os.Interrupt:
		return 130
	case syscall.SIGTERM:
		return 143
	case syscall.SIGHUP:
		return 129
	default:
		return 1
	}
}
