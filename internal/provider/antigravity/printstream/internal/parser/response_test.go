package parser

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	printcontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/contract"
	printenv "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/internal/envelope"
	printfixture "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/internal/fixture"
	agyfixture "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/testsupport"
)

func TestResponseSinkRetainsBatchCapacityAndExactOutput(t *testing.T) {
	payload := bytes.Repeat([]byte("x"), printenv.ResponseBufferBytes*4+123)
	writer := &countingResponseWriter{}
	sink := newResponseSink(writer)
	for _, value := range payload {
		if err := sink.emit([]byte{value}, rune(value)); err != nil {
			t.Fatal(err)
		}
	}
	sink.flush()
	if sink.writerErr != nil {
		t.Fatal(sink.writerErr)
	}
	if !bytes.Equal(writer.Bytes(), payload) {
		t.Fatalf("response bytes changed: got=%d want=%d", writer.Len(), len(payload))
	}
	if cap(sink.buffer) < printenv.ResponseBufferBytes {
		t.Fatalf("response buffer capacity was not retained: cap=%d", cap(sink.buffer))
	}
	maxWrites := (len(payload)+printenv.ResponseBufferBytes-1)/printenv.ResponseBufferBytes + 1
	if writer.writes > maxWrites {
		t.Fatalf("response batching regressed: writes=%d bound=%d", writer.writes, maxWrites)
	}
}

func TestResponseSinkHandlesPartialWritesAndShortWriteDrain(t *testing.T) {
	payload := bytes.Repeat([]byte("partial-write"), printenv.ResponseBufferBytes/len("partial-write")+37)
	partial := &partialResponseWriter{chunk: 137}
	sink := newResponseSink(partial)
	if err := sink.emit(payload, 'x'); err != nil {
		t.Fatal(err)
	}
	sink.flush()
	if sink.writerErr != nil || !bytes.Equal(partial.Bytes(), payload) {
		t.Fatalf("partial writer result err=%v bytes=%d want=%d", sink.writerErr, partial.Len(), len(payload))
	}
	if cap(sink.buffer) < printenv.ResponseBufferBytes || len(sink.buffer) != 0 {
		t.Fatalf("partial flush did not reset reusable buffer: len=%d cap=%d", len(sink.buffer), cap(sink.buffer))
	}

	response := strings.Repeat("drain", printenv.ResponseBufferBytes)
	encodedResponse, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	stdout := printfixture.WithResponse(agyfixture.Conversation, printcontract.StatusSuccess, encodedResponse, "")
	reader := &printfixture.Reader{Data: stdout, Chunk: 11}
	short := &shortResponseWriter{remaining: 37}
	result := Parse(reader, short)
	if result.Semantic != nil || !errors.Is(result.Operation, io.ErrShortWrite) {
		t.Fatalf("short writer result semantic=%v operation=%v", result.Semantic, result.Operation)
	}
	if reader.Offset != len(stdout) || !reader.EOF {
		t.Fatalf("short writer did not drain stdout: %+v", reader)
	}
	if !bytes.Equal(short.Bytes(), []byte(response[:37])) {
		t.Fatalf("short writer output changed: got=%d want=%d", short.Len(), 37)
	}
}

type countingResponseWriter struct {
	bytes.Buffer
	writes int
}

func (w *countingResponseWriter) Write(data []byte) (int, error) {
	w.writes++
	return w.Buffer.Write(data)
}

type partialResponseWriter struct {
	bytes.Buffer
	chunk  int
	writes int
}

func (w *partialResponseWriter) Write(data []byte) (int, error) {
	w.writes++
	n := w.chunk
	if n > len(data) {
		n = len(data)
	}
	if n <= 0 {
		return 0, nil
	}
	if _, err := w.Buffer.Write(data[:n]); err != nil {
		return 0, err
	}
	return n, nil
}

type shortResponseWriter struct {
	bytes.Buffer
	remaining int
}

func (w *shortResponseWriter) Write(data []byte) (int, error) {
	if w.remaining == 0 {
		return 0, nil
	}
	n := w.remaining
	if n > len(data) {
		n = len(data)
	}
	if _, err := w.Buffer.Write(data[:n]); err != nil {
		return 0, err
	}
	w.remaining -= n
	return n, nil
}
