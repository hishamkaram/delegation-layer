// Package controlinput reads bounded command inputs without taking ownership of stdin.
package controlinput

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/boundedio"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"golang.org/x/sys/unix"
)

func ReadJSON(ctx context.Context, path string, input io.Reader, destination any) (resultErr error) {
	if path != "-" {
		file, err := openRegular(path)
		if err != nil {
			return err
		}
		defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
		input = file
	}
	if input == nil {
		return errors.New("connector JSON stdin unavailable")
	}
	data, err := io.ReadAll(io.LimitReader(reader{ctx: ctx, input: input}, controlrecord.MaxControlRecordSize+1))
	if err != nil {
		return err
	}
	return controlrecord.DecodeStrict(data, destination)
}

func openRegular(path string) (*os.File, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, errors.New("connector JSON path must be a regular file")
	}
	file, err := os.OpenFile(path, os.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	if !opened.Mode().IsRegular() || !os.SameFile(before, opened) {
		return nil, errors.Join(errors.New("connector JSON path changed or is not regular"), file.Close())
	}
	return file, nil
}

// The command borrows stdin exclusively; it never closes it, changes descriptor
// flags/deadlines, or starts a reader goroutine that could outlive cancellation.
type reader struct {
	ctx   context.Context
	input io.Reader
}

func (r reader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	switch input := r.input.(type) {
	case *os.File:
		info, err := input.Stat()
		if err != nil {
			return 0, err
		}
		if info.Mode().IsRegular() {
			return input.Read(buffer)
		}
		if info.Mode()&(os.ModeNamedPipe|os.ModeSocket) == 0 {
			return 0, errors.New("connector JSON stdin must be a regular file, pipe or socket")
		}
		return r.readPollable(input, buffer)
	case *bytes.Reader, *bytes.Buffer, *strings.Reader:
		return r.input.Read(buffer)
	default:
		return 0, errors.New("connector JSON input requires a file or finite memory reader")
	}
}

func (r reader) readPollable(file *os.File, buffer []byte) (int, error) {
	connection, err := file.SyscallConn()
	if err != nil {
		return 0, err
	}
	var count int
	var readErr error
	controlErr := connection.Control(func(fd uintptr) {
		count, readErr = r.readPollDescriptor(fd, buffer)
	})
	if controlErr != nil {
		return count, errors.Join(readErr, controlErr)
	}
	return count, readErr
}

func (r reader) readPollDescriptor(fd uintptr, buffer []byte) (int, error) {
	if fd > 1<<31-1 {
		return 0, errors.New("connector JSON input descriptor outside poll range")
	}
	// The range check above makes the native poll descriptor conversion exact.
	poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	for {
		if err := r.ctx.Err(); err != nil {
			return 0, err
		}
		count, err := unix.Poll(poll, 25)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return 0, err
		}
		if count == 0 {
			continue
		}
		if poll[0].Revents&unix.POLLNVAL != 0 {
			return 0, errors.New("connector JSON input descriptor invalid")
		}
		n, readErr := unix.Read(int(fd), buffer)
		if errors.Is(readErr, unix.EINTR) || errors.Is(readErr, unix.EAGAIN) {
			continue
		}
		if readErr != nil {
			return 0, readErr
		}
		if n == 0 {
			return 0, io.EOF
		}
		return n, nil
	}
}

// ReadToken reads a workspace token verbatim. The file is owned by this call,
// unlike borrowed JSON stdin, and is settled before returning its bytes.
func ReadToken(ctx context.Context, path string) ([]byte, error) {
	file, err := openRegular(path)
	if err != nil {
		return nil, err
	}
	data, readErr := boundedio.ReadBounded(reader{ctx: ctx, input: file}, controlrecord.MaxControlRecordSize)
	if err = errors.Join(readErr, file.Close()); err != nil {
		return nil, err
	}
	return data, nil
}
