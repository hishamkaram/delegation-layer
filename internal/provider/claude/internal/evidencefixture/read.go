package evidencefixture

import (
	"bytes"
	"fmt"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
)

type Evidence struct {
	Stdout       []byte
	Stderr       []byte
	StdoutReader io.Reader
	StderrReader io.Reader
}

func (e *Evidence) Read(stream predicate.Stream, consume func(io.Reader) error) error {
	var reader io.Reader
	switch stream {
	case predicate.Stdout:
		reader = e.StdoutReader
		if reader == nil {
			reader = bytes.NewReader(e.Stdout)
		}
	case predicate.Stderr:
		reader = e.StderrReader
		if reader == nil {
			reader = bytes.NewReader(e.Stderr)
		}
	default:
		return fmt.Errorf("unknown stream %v", stream)
	}
	return consume(reader)
}
