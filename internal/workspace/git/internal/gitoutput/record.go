package gitoutput

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
)

func ReadNUL(reader *bufio.Reader) ([]byte, error) {
	record, err := reader.ReadBytes(0)
	if err != nil {
		if errors.Is(err, os.ErrClosed) {
			return nil, err
		}
		if errors.Is(err, context.Canceled) {
			return nil, err
		}
		if errors.Is(err, io.EOF) {
			if len(record) == 0 {
				return nil, io.EOF
			}
			return nil, fmt.Errorf("malformed NUL-delimited Git output: %w", io.ErrUnexpectedEOF)
		}
		return nil, fmt.Errorf("malformed NUL-delimited Git output: %w", err)
	}
	return record[:len(record)-1], nil
}
