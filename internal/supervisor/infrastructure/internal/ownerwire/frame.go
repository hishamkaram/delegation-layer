package ownerwire

import (
	"bufio"
	"errors"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// frameError preserves error identity without rendering untrusted JSON or
// domain-validation diagnostics. Wire input is not sealed task evidence.
type frameError struct{ cause error }

func (frameError) Error() string   { return "infrastructure owner control frame failed" }
func (e frameError) Unwrap() error { return e.cause }

func Invalid(identity prooferr.DurabilityVerdict, cause error) error {
	return frameError{prooferr.Classify(identity, cause)}
}

// Read consumes exactly one bounded frame. Transport faults retain their identity.
func Read(input *bufio.Reader, identity prooferr.DurabilityVerdict) ([]byte, error) {
	var data []byte
	for {
		part, err := input.ReadSlice('\n')
		if len(part) > controlrecord.MaxControlRecordSize-len(data) {
			return nil, Invalid(identity, controlrecord.ErrControlRecordTooBig)
		}
		data = append(data, part...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil {
			if len(data) > 0 {
				err = errors.Join(io.ErrUnexpectedEOF, err)
			}
			return nil, frameError{err}
		}
		return data, nil
	}
}

// Write sends one validated, canonical frame without retrying a partial write.
func Write(writer io.Writer, data []byte, identity prooferr.DurabilityVerdict) error {
	if len(data) > controlrecord.MaxControlRecordSize {
		return Invalid(identity, controlrecord.ErrControlRecordTooBig)
	}
	n, err := writer.Write(data)
	if err != nil {
		return frameError{err}
	}
	if n != len(data) {
		return frameError{io.ErrShortWrite}
	}
	return nil
}
