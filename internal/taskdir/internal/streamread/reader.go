package streamread

import (
	"context"
	"io"
)

// New checks cancellation before and after each read, preserving partial bytes.
func New(ctx context.Context, input io.Reader) io.Reader {
	return contextReader{ctx: ctx, reader: input}
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	read, err := r.reader.Read(buffer)
	if contextErr := r.ctx.Err(); contextErr != nil {
		return read, contextErr
	}
	return read, err
}
