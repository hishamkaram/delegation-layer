//go:build darwin || linux

package stimulus

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

const (
	triggerTimeout = 30 * time.Second
	signalTimeout  = time.Second
)

// Await runs only in the fixture's independent session leader. It must be
// the sole reader of its inherited pipe. EOF (including cleanup) never arms it.
func Await(in *os.File) error {
	if !testing.Testing() || in == nil {
		return errors.New("interruption requires a test fixture and trigger pipe")
	}
	if err := readTrigger(in); err != nil {
		return err
	}
	pid := os.Getpid()
	group, err := unix.Getpgid(0)
	if err != nil {
		return fmt.Errorf("read fixture group: %w", err)
	}
	session, err := unix.Getsid(0)
	if err != nil {
		return fmt.Errorf("read fixture session: %w", err)
	}
	if pid <= 1 || pid != group || pid != session {
		return errors.New("fixture is not its own independent group and session leader")
	}
	if err = unix.Kill(0, unix.SIGTERM); err != nil {
		return fmt.Errorf("interrupt fixture's own group: %w", err)
	}
	// A masked or ignored signal must not strand the parent's Wait.
	time.Sleep(signalTimeout)
	return errors.New("fixture survived its own group interruption")
}

func readTrigger(in *os.File) error {
	fd := in.Fd()
	if fd > math.MaxInt32 {
		return errors.New("invalid trigger descriptor")
	}
	poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	deadline := time.Now().Add(triggerTimeout)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return fmt.Errorf("waiting for interruption trigger: %w", os.ErrDeadlineExceeded)
		}
		n, err := unix.Poll(poll, int((remaining+time.Millisecond-1)/time.Millisecond))
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return fmt.Errorf("poll interruption trigger: %w", err)
		}
		if n == 0 {
			continue
		}
		if poll[0].Revents&unix.POLLIN == 0 {
			return fmt.Errorf("interruption trigger unavailable (events %d)", poll[0].Revents)
		}
		var token [1]byte
		if _, err = io.ReadFull(in, token[:]); err != nil {
			return fmt.Errorf("read interruption trigger: %w", err)
		}
		if token[0] != trigger {
			return errors.New("invalid interruption trigger")
		}
		return nil
	}
}

// StopSelf terminates only the test process executing this call.
func StopSelf() error {
	if !testing.Testing() {
		return errors.New("self-stop requires a test fixture")
	}
	pid := os.Getpid()
	if pid <= 1 {
		return errors.New("refusing to stop the initial process")
	}
	if err := unix.Kill(pid, unix.SIGKILL); err != nil {
		return fmt.Errorf("stop fixture: %w", err)
	}
	time.Sleep(signalTimeout)
	return errors.New("fixture survived self-stop")
}
