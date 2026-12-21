package providerjson

import (
	"errors"
	"io"
	"strings"
	"testing"
)

type interruptedStream struct {
	*jsonlErrorReader
	io.ReaderAt
}

func TestJoinedReaderFaultCannotEndEvidenceCleanly(t *testing.T) {
	failure := errors.New("native reader failed")
	source := func() interruptedStream {
		const payload = "true\n"
		return interruptedStream{
			jsonlErrorReader: &jsonlErrorReader{data: []byte(payload), err: errors.Join(io.EOF, failure)},
			ReaderAt:         strings.NewReader(payload),
		}
	}
	if _, err := Document(source()); !errors.Is(err, failure) {
		t.Errorf("document read error = %v", err)
	}
	semanticFault := errors.New("bad record")
	semantic, read := ReadRecords(source(), func(Value, uint64) error { return semanticFault })
	if !errors.Is(semantic, semanticFault) || !errors.Is(read, failure) {
		t.Errorf("records semantic=%v read=%v", semantic, read)
	}
	semantic, read = ReadJSONL(source(), 16, func([]byte) error { return semanticFault })
	if !errors.Is(semantic, semanticFault) || !errors.Is(read, failure) {
		t.Errorf("JSONL semantic=%v read=%v", semantic, read)
	}
	if err := DrainReader(source()); !errors.Is(err, failure) {
		t.Errorf("drained stream error = %v", err)
	}
}
