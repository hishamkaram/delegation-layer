package evidencefixture

import (
	"bytes"
	"fmt"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

type Evidence struct {
	Stdout       []byte
	Stderr       []byte
	Artifact     *[]byte
	StdoutReader io.Reader
	StderrReader io.Reader
	ArtifactErr  error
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
	if resettable, ok := reader.(interface{ ResetRead() }); ok {
		resettable.ResetRead()
	}
	return consume(reader)
}

func (e *Evidence) ReadNamed(name string, consume func(io.Reader) error) error {
	if name != cxcontract.OutputName {
		return task.ErrEvidenceFault
	}
	if e.ArtifactErr != nil {
		return e.ArtifactErr
	}
	if e.Artifact == nil {
		return predicate.ErrEvidenceAbsent
	}
	return consume(bytes.NewReader(*e.Artifact))
}
