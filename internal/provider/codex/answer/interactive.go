package answer

import (
	"errors"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/provider/answers"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

const interactiveLabel = "interaction answer"

// Span locates one selected answer record and names what it responds to.
type Span struct {
	Start  int64
	End    int64
	Origin answers.Origin
}

// CopyInteractive publishes the selected answers of an app-server turn. One
// answer is copied byte-exact; several use the shared result sections. Every
// answer is decoded once before the first byte is written, so unreadable text
// cannot leave a partial result.
func CopyInteractive(raw predicate.Evidence, spans []Span, out io.Writer) error {
	if len(spans) == 0 {
		return errors.New("no selected Codex interaction answer")
	}
	sizes := make([]int64, len(spans))
	if err := visitSelected(raw, spans, currentAppServerFinalText, interactiveLabel, func(index int, text providerjson.Value) error {
		digest := newCurrentDigest()
		err := text.CopyString(&currentOutputWriter{digest: digest, out: io.Discard})
		sizes[index] = digest.length
		return err
	}); err != nil {
		return err
	}
	if len(spans) == 1 {
		_, err := copySelected(raw, spans[0].Start, spans[0].End, out, currentAppServerFinalText, interactiveLabel)
		return err
	}
	sections, err := answers.Begin(out)
	if err != nil {
		return err
	}
	return visitSelected(raw, spans, currentAppServerFinalText, interactiveLabel, func(index int, text providerjson.Value) error {
		appendErr := sections.Append(int64(index), spans[index].Origin, sizes[index], func(body io.Writer) error {
			return text.CopyString(body)
		})
		if appendErr != nil {
			return &currentAnswerWriteError{err: appendErr}
		}
		return nil
	})
}
