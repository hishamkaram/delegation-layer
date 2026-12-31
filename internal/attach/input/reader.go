// Package input reads the messages that a watcher sends to its task: one JSON
// object on each line.
package input

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inputpoll"
)

const (
	// MaxLineBytes bounds one line with its newline.
	MaxLineBytes = 1 << 20
	chunkBytes   = 64 << 10
)

// UnsupportedError refuses an input that cannot be read without the risk of
// waiting forever.
type UnsupportedError struct{ cause string }

func (e *UnsupportedError) Error() string { return "messages cannot be read: " + e.cause }

// ReadError means that the input broke. Its end is not an error.
type ReadError struct{ Cause error }

func (e *ReadError) Error() string { return "reading messages: " + e.Cause.Error() }
func (e *ReadError) Unwrap() error { return e.Cause }

// Reader keeps an unfinished line between calls. It borrows its file and must
// be the only reader of it.
type Reader struct {
	file  *os.File
	chunk []byte
	// pending is what was read and not returned yet. searched counts its first
	// bytes that hold no newline.
	pending  []byte
	searched int
	number   uint64
	// discarding skips the rest of a line that was too long.
	discarding, ended bool
}

func NewReader(source io.Reader) (*Reader, error) {
	file, ok := source.(*os.File)
	if !ok || file == nil {
		return nil, &UnsupportedError{cause: "the input is not a file, pipe or socket"}
	}
	info, err := file.Stat()
	if err != nil {
		return nil, &UnsupportedError{cause: err.Error()}
	}
	if inputpoll.Supported(info.Mode()) {
		return &Reader{file: file, chunk: make([]byte, chunkBytes)}, nil
	}
	// The null device has no input. macOS cannot poll it.
	null, err := os.Stat(os.DevNull)
	if err != nil {
		return nil, &UnsupportedError{cause: err.Error()}
	}
	if os.SameFile(info, null) {
		return &Reader{file: file, ended: true}, nil
	}
	return nil, &UnsupportedError{cause: "the input is a terminal or another device; use a file, pipe or socket"}
}

// Ended reports that no line will come any more.
func (r *Reader) Ended() bool { return r.ended && len(r.pending) == 0 }

// Next waits for one line at most as long as wait. line is nil if none was
// complete; read then still reports whether anything came. One call reads at
// most a line of the largest size, so endless input cannot hold its caller.
func (r *Reader) Next(ctx context.Context, wait time.Duration) (line *Line, read bool, err error) {
	deadline := time.Now().Add(wait)
	for budget := MaxLineBytes + 1; ; {
		if line = r.take(); line != nil || r.ended || budget <= 0 {
			return line, read, nil
		}
		chunk := r.chunk[:min(chunkBytes, budget)]
		count, ready, readErr := inputpoll.Read(ctx, r.file, chunk, time.Until(deadline))
		if ctx.Err() != nil {
			return nil, read, ctx.Err()
		}
		if errors.Is(readErr, io.EOF) {
			r.ended = true
			continue
		}
		if readErr != nil {
			return nil, read, &ReadError{Cause: readErr}
		}
		if !ready {
			if !time.Now().Before(deadline) {
				return nil, read, nil
			}
			continue
		}
		read = true
		budget -= count
		r.pending = append(r.pending, chunk[:count]...)
	}
}

// take returns the next line that is complete, too long or the last one.
func (r *Reader) take() *Line {
	for {
		data, complete := r.cut()
		switch {
		case r.discarding:
			if !complete {
				r.drop()
				return nil
			}
			r.discarding = false
			continue
		case complete && len(data) < MaxLineBytes:
			return r.line(data)
		case complete:
			return r.refuse()
		case len(r.pending) >= MaxLineBytes:
			r.discarding = !r.ended
			r.drop()
			return r.refuse()
		case r.ended && len(r.pending) > 0:
			data = r.pending
			r.drop()
			return r.line(data)
		}
		return nil
	}
}

// cut removes the first line if its newline has arrived.
func (r *Reader) cut() (data []byte, complete bool) {
	at := bytes.IndexByte(r.pending[r.searched:], '\n')
	if at < 0 {
		r.searched = len(r.pending)
		return nil, false
	}
	at += r.searched
	data = r.pending[:at]
	r.pending, r.searched = r.pending[at+1:], 0
	return data, true
}

func (r *Reader) drop() { r.pending, r.searched = nil, 0 }

func (r *Reader) line(data []byte) *Line {
	r.number++
	message, err := decode(data)
	return &Line{Number: r.number, Message: message, Err: err}
}

func (r *Reader) refuse() *Line {
	r.number++
	return &Line{Number: r.number, Err: tooLong()}
}
