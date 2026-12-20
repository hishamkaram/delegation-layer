package testpipe

import (
	"errors"
	"os"
	"testing"
)

func New(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		CheckClose(t, reader.Close())
		CheckClose(t, writer.Close())
	})
	return reader, writer
}

func CheckClose(t *testing.T, err error) {
	t.Helper()
	if err != nil && !errors.Is(err, os.ErrClosed) {
		t.Error(err)
	}
}
