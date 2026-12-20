package answer

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"unicode"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/provider/codex/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

// Digest is a streaming length/hash/nonblank summary of a decoded
// answer. It never retains answer bytes.
type Digest struct {
	hash     hash.Hash
	length   int64
	nonblank bool
}

func newCurrentDigest() *Digest { return &Digest{hash: sha256.New()} }

func (d *Digest) Write(data []byte) (int, error) {
	n, err := d.hash.Write(data)
	if err != nil {
		return n, err
	}
	if n != len(data) {
		return n, io.ErrShortWrite
	}
	d.length += int64(n)
	for _, r := range string(data) {
		if !unicode.IsSpace(r) {
			d.nonblank = true
			break
		}
	}
	return n, nil
}

func (d *Digest) sum() []byte { return d.hash.Sum(nil) }

type currentAnswerWriteError struct{ err error }

func (e *currentAnswerWriteError) Error() string { return e.err.Error() }
func (e *currentAnswerWriteError) Unwrap() error { return e.err }

type currentOutputWriter struct {
	digest *Digest
	out    io.Writer
}

func (w *currentOutputWriter) Write(data []byte) (int, error) {
	if w.out == nil {
		return 0, &currentAnswerWriteError{err: errors.New("nil Codex answer sink")}
	}
	n, err := w.out.Write(data)
	if n < 0 || n > len(data) {
		return n, &currentAnswerWriteError{err: fmt.Errorf("codex answer sink returned invalid byte count %d", n)}
	}
	if err != nil {
		return n, &currentAnswerWriteError{err: err}
	}
	if n != len(data) {
		return n, &currentAnswerWriteError{err: io.ErrShortWrite}
	}
	return w.digest.Write(data)
}

func ReadArtifact(raw predicate.Evidence, outputName string) (Digest, bool, error) {
	named, ok := raw.(predicate.NamedEvidence)
	if !ok {
		return Digest{}, false, errors.New("codex predicate requires named evidence")
	}
	digest := newCurrentDigest()
	err := named.ReadNamed(outputName, func(reader io.Reader) error {
		_, copyErr := io.Copy(digest, reader)
		return copyErr
	})
	if errors.Is(err, predicate.ErrEvidenceAbsent) {
		return Digest{}, false, nil
	}
	if err != nil {
		return Digest{}, false, err
	}
	return *digest, true, nil
}

func currentFinalText(value providerjson.Value) (providerjson.Value, error) {
	typeFields, err := value.Object("type")
	if err != nil {
		return providerjson.Value{}, err
	}
	typeName, err := streamfield.RequiredString(typeFields, "type", streamfield.MaxItemTypeBytes)
	if err != nil || typeName != streamfield.ItemCompleted {
		return providerjson.Value{}, errors.New("selected Codex record is not item.completed")
	}
	topFields, err := value.Object("item")
	if err != nil {
		return providerjson.Value{}, err
	}
	itemValue, ok := topFields["item"]
	if !ok {
		return providerjson.Value{}, errors.New("selected Codex record has no item")
	}
	itemFields, err := itemValue.Object("type", "id", "text")
	if err != nil {
		return providerjson.Value{}, err
	}
	typeName, err = streamfield.RequiredString(itemFields, "type", streamfield.MaxItemTypeBytes)
	if err != nil || typeName != streamfield.AgentMessage {
		return providerjson.Value{}, errors.New("selected Codex record is not an agent message")
	}
	if _, err = streamfield.RequiredString(itemFields, "id", streamfield.MaxItemIDBytes); err != nil {
		return providerjson.Value{}, err
	}
	textValue, ok := itemFields["text"]
	if !ok {
		return providerjson.Value{}, errors.New("selected agent message has no text")
	}
	return textValue, nil
}

func digestsEqual(left, right Digest) bool {
	return left.length == right.length && bytes.Equal(left.sum(), right.sum())
}

func currentAppServerFinalText(value providerjson.Value) (providerjson.Value, error) {
	top, err := value.Object("method", "params")
	if err != nil {
		return providerjson.Value{}, err
	}
	method, err := streamfield.RequiredString(top, "method", streamfield.MaxItemTypeBytes)
	if err != nil || method != "item/completed" {
		return providerjson.Value{}, errors.New("selected Codex record is not item/completed")
	}
	params, err := streamfield.Params(top)
	if err != nil {
		return providerjson.Value{}, err
	}
	selected, err := params.Object("item")
	if err != nil {
		return providerjson.Value{}, err
	}
	itemValue, ok := selected["item"]
	if !ok {
		return providerjson.Value{}, errors.New("selected Codex item is missing")
	}
	itemFields, err := itemValue.Object("type", "phase")
	if err != nil {
		return providerjson.Value{}, err
	}
	typeName, err := streamfield.RequiredString(itemFields, "type", streamfield.MaxItemTypeBytes)
	if err != nil || typeName != "agentMessage" {
		return providerjson.Value{}, errors.New("selected Codex item is not an agent message")
	}
	if phaseValue, exists := itemFields["phase"]; exists {
		phase, phaseErr := phaseValue.String(streamfield.MaxItemTypeBytes)
		if phaseErr != nil || phase == "commentary" {
			return providerjson.Value{}, errors.New("selected Codex item is not a final agent message")
		}
	}
	itemFields, err = itemValue.Object("type", "phase", "text")
	if err != nil {
		return providerjson.Value{}, err
	}
	textValue, ok := itemFields["text"]
	if !ok {
		return providerjson.Value{}, errors.New("selected Codex final text is missing")
	}
	return textValue, nil
}

func (artifact Digest) Matches(final Digest) bool {
	return artifact.length != 0 && digestsEqual(artifact, final)
}

func CopyExec(raw predicate.Evidence, start, end int64, out io.Writer) (Digest, error) {
	return copySelected(raw, start, end, out, currentFinalText, "answer")
}

func CopyInteractive(raw predicate.Evidence, start, end int64, out io.Writer) (Digest, error) {
	return copySelected(raw, start, end, out, currentAppServerFinalText, "interaction answer")
}

func copySelected(raw predicate.Evidence, start, end int64, out io.Writer, extract func(providerjson.Value) (providerjson.Value, error), label string) (Digest, error) {
	digest := newCurrentDigest()
	writer := &currentOutputWriter{digest: digest, out: out}
	var found bool
	var semanticErr, readErr error
	readErr = raw.Read(predicate.Stdout, func(reader io.Reader) error {
		semanticErr, readErr = providerjson.ReadRecords(reader, func(value providerjson.Value, _ uint64) error {
			if value.Start != start || value.End != end {
				return nil
			}
			found = true
			textValue, err := extract(value)
			if err != nil {
				return err
			}
			return textValue.CopyString(writer)
		})
		return readErr
	})
	if readErr != nil {
		return Digest{}, readErr
	}
	if semanticErr != nil {
		var writeErr *currentAnswerWriteError
		if errors.As(semanticErr, &writeErr) {
			return Digest{}, writeErr.err
		}
		return Digest{}, fmt.Errorf("streaming current Codex %s: %w", label, semanticErr)
	}
	if !found {
		return Digest{}, fmt.Errorf("selected Codex %s record was not found", label)
	}
	return *digest, nil
}
