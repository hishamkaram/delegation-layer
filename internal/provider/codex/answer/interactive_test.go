package answer

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/provider/answers"
	cxfixture "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/evidencefixture"
)

const (
	firstText  = "first \\u00e9 \\\"quoted\\\"\\n"
	firstBytes = "first é \"quoted\"\n"
)

func answerRecord(text string) string {
	return `{"method":"item/completed","params":{"item":{"type":"agentMessage","text":"` + text + `"}}}`
}

// recorded returns the raw stream of the records and the span of each.
func recorded(origins []answers.Origin, records ...string) (*cxfixture.Evidence, []Span) {
	var stream strings.Builder
	spans := make([]Span, len(records))
	for index, record := range records {
		start := int64(stream.Len())
		stream.WriteString(record + "\n")
		spans[index] = Span{Start: start, End: start + int64(len(record)), Origin: origins[index]}
	}
	return &cxfixture.Evidence{Stdout: []byte(stream.String())}, spans
}

func TestOneInteractiveAnswerIsByteExact(t *testing.T) {
	evidence, spans := recorded([]answers.Origin{answers.Caller}, answerRecord(firstText))
	var out bytes.Buffer
	if err := CopyInteractive(evidence, spans, &out); err != nil || out.String() != firstBytes {
		t.Fatalf("answer=%q err=%v", out.String(), err)
	}
}

func TestSeveralInteractiveAnswersUseTheSharedSections(t *testing.T) {
	evidence, spans := recorded([]answers.Origin{answers.Caller, answers.Guidance}, answerRecord(firstText), answerRecord("second"))
	var want, out bytes.Buffer
	sections, err := answers.Begin(&want)
	if err != nil {
		t.Fatal(err)
	}
	for index, text := range []string{firstBytes, "second"} {
		if err = sections.Append(int64(index), spans[index].Origin, int64(len(text)), func(body io.Writer) error {
			_, writeErr := io.WriteString(body, text)
			return writeErr
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err = CopyInteractive(evidence, spans, &out); err != nil || out.String() != want.String() {
		t.Fatalf("answer=%q want=%q err=%v", out.String(), want.String(), err)
	}
}

func TestUnreadableAnswerPublishesNothing(t *testing.T) {
	evidence, spans := recorded([]answers.Origin{answers.Caller, answers.Guidance}, answerRecord("first"), answerRecord(`broken \\x`))
	evidence.Stdout = bytes.Replace(evidence.Stdout, []byte(`\\x`), []byte(` \x`), 1)
	var out bytes.Buffer
	if err := CopyInteractive(evidence, spans, &out); err == nil || out.Len() != 0 {
		t.Fatalf("answer=%q err=%v", out.String(), err)
	}
	if err := CopyInteractive(evidence, nil, &out); err == nil {
		t.Fatal("published without an answer")
	}
}

func TestAnswerWriteFailureIsReported(t *testing.T) {
	writeErr := errors.New("disk full")
	evidence, spans := recorded([]answers.Origin{answers.Caller, answers.Guidance}, answerRecord("first"), answerRecord("second"))
	if err := CopyInteractive(evidence, spans, failingWriter{writeErr}); !errors.Is(err, writeErr) {
		t.Fatalf("err=%v", err)
	}
}

type failingWriter struct{ err error }

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }
