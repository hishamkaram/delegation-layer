// Package inputpoll reads from a borrowed file without waiting longer than its
// caller allows. It never closes the file, changes its descriptor flags or
// deadlines, or starts a goroutine. The caller must be the file's only reader:
// another one could take the bytes between the poll and the read.
package inputpoll

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// step bounds one poll, so a caller that waits longer still notices cancellation.
const step = 25 * time.Millisecond

// Supported reports whether a file of this mode can be read here. Devices
// cannot: a terminal can stop its reader, and polling others differs by system.
func Supported(mode os.FileMode) bool {
	return mode.IsRegular() || mode&(os.ModeNamedPipe|os.ModeSocket) != 0
}

// Read waits for input at most wait, and never longer than one step. ready is
// false if there was none yet. The end of the input is io.EOF.
func Read(ctx context.Context, file *os.File, buffer []byte, wait time.Duration) (count int, ready bool, err error) {
	if err = ctx.Err(); err != nil {
		return 0, false, err
	}
	connection, err := file.SyscallConn()
	if err != nil {
		return 0, false, err
	}
	controlErr := connection.Control(func(fd uintptr) {
		count, ready, err = readDescriptor(fd, buffer, min(max(wait, 0), step))
	})
	if controlErr != nil {
		return count, ready, errors.Join(err, controlErr)
	}
	// Readers compare io.EOF by identity, so it stays unwrapped.
	return count, ready, err
}

func readDescriptor(fd uintptr, buffer []byte, wait time.Duration) (int, bool, error) {
	if fd > 1<<31-1 {
		return 0, false, errors.New("input descriptor outside poll range")
	}
	// The range check above makes the native poll descriptor conversion exact.
	poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	count, err := unix.Poll(poll, int(wait.Milliseconds()))
	if errors.Is(err, unix.EINTR) || (err == nil && count == 0) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if poll[0].Revents&unix.POLLNVAL != 0 {
		return 0, false, errors.New("input descriptor invalid")
	}
	n, err := unix.Read(int(fd), buffer)
	switch {
	case errors.Is(err, unix.EINTR), errors.Is(err, unix.EAGAIN):
		return 0, false, nil
	case err != nil:
		return 0, false, err
	case n == 0:
		return 0, true, io.EOF
	}
	return n, true, nil
}
