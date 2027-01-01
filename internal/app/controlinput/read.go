// Package controlinput reads bounded command inputs without taking ownership of stdin.
package controlinput

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/boundedio"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/inputpoll"
	"golang.org/x/sys/unix"
)

// pollInterval only paces the wait; input or cancellation ends it.
const pollInterval = 25 * time.Millisecond

func ReadJSON(ctx context.Context, path string, input io.Reader, destination any) (resultErr error) {
	if path != "-" {
		file, err := openRegular(path)
		if err != nil {
			return unreadable(err)
		}
		defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
		input = file
	}
	if input == nil {
		return unreadable(errStdinUnavailable)
	}
	data, err := io.ReadAll(io.LimitReader(reader{ctx: ctx, input: input}, controlrecord.MaxControlRecordSize+1))
	if err != nil {
		return unreadable(err)
	}
	return invalid(controlrecord.DecodeStrict(data, destination))
}

// ReadAnswers reads a JSON file that a person names for one answer. Unlike
// ReadJSON it follows a link and accepts a pipe, and - is no stdin here.
func ReadAnswers(path string, destination any) (resultErr error) {
	file, err := os.Open(path)
	if err != nil {
		return unreadable(err)
	}
	defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
	data, err := io.ReadAll(io.LimitReader(file, controlrecord.MaxControlRecordSize+1))
	if err != nil {
		return unreadable(err)
	}
	return Decode(data, destination)
}

// Decode reads a JSON document that the caller already holds.
func Decode(data []byte, destination any) error {
	return invalid(controlrecord.DecodeStrict(data, destination))
}

func openRegular(path string) (*os.File, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, errNotRegular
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
		if !inputpoll.Supported(info.Mode()) {
			return 0, errors.New("connector JSON stdin must be a regular file, pipe or socket")
		}
		if info.Mode().IsRegular() {
			return input.Read(buffer)
		}
		return r.readPollable(input, buffer)
	case *bytes.Reader, *bytes.Buffer, *strings.Reader:
		return r.input.Read(buffer)
	default:
		return 0, errors.New("connector JSON input requires a file or finite memory reader")
	}
}

func (r reader) readPollable(file *os.File, buffer []byte) (int, error) {
	for {
		count, ready, err := inputpoll.Read(r.ctx, file, buffer, pollInterval)
		if ready || err != nil {
			return count, err
		}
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
