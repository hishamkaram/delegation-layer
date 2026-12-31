package answer

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/provider/pi/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/providerjson/fieldfault"
)

type Summary struct {
	digest   [sha256.Size]byte
	length   int64
	nonblank bool
	seen     bool
}

type piSummaryWriter struct {
	hash     hash.Hash
	length   int64
	nonblank bool
}

func (w *piSummaryWriter) Write(p []byte) (int, error) {
	if strings.TrimSpace(string(p)) != "" {
		w.nonblank = true
	}
	if _, err := w.hash.Write(p); err != nil {
		return 0, err
	}
	w.length += int64(len(p))
	return len(p), nil
}

func (w *piSummaryWriter) summary() Summary {
	var summary Summary
	summary.length = w.length
	summary.nonblank = w.nonblank
	copy(summary.digest[:], w.hash.Sum(nil))
	summary.seen = true
	return summary
}

// SummarizeString accepts one JSON string. Deltas and text blocks cannot
// use the array alternative allowed for a complete message.
func SummarizeString(value providerjson.Value) (Summary, error) {
	writer := &piSummaryWriter{hash: sha256.New()}
	if err := value.CopyString(writer); err != nil {
		return Summary{}, err
	}
	return writer.summary(), nil
}

func Equal(left, right Summary) bool {
	return left.seen == right.seen && left.length == right.length && left.digest == right.digest
}

func CopyMessage(reader io.Reader, start, end int64, out io.Writer) error {
	if start < 0 || end <= start {
		return errors.New("pi turn answer range is invalid")
	}
	var found bool
	semanticErr, readErr := providerjson.ReadRecords(reader, func(record providerjson.Value, _ uint64) error {
		if start < record.Start || end > record.End {
			return nil
		}
		found = true
		return CopyRecordMessage(record, start, end, out)
	})
	if err := errors.Join(semanticErr, readErr); err != nil {
		return err
	}
	if !found {
		return errors.New("selected Pi turn answer record was not found")
	}
	return nil
}

// CopyRecordMessage writes the text of the message at start and end inside
// record, which the caller is reading.
func CopyRecordMessage(record providerjson.Value, start, end int64, out io.Writer) error {
	message := providerjson.Value{Reader: record.Reader, Start: start, End: end}
	fields, err := message.Object("role", "content")
	if err != nil {
		return err
	}
	content, ok := fields["content"]
	if !ok {
		return errors.New("pi turn answer content is missing")
	}
	if err := content.CopyString(out); err == nil {
		return nil
	} else {
		var fieldErr *fieldfault.FieldError
		if !errors.As(err, &fieldErr) {
			return err
		}
	}
	return content.Array(func(block providerjson.Value) error {
		blockFields, err := block.Object("type")
		if err != nil {
			return err
		}
		kind, err := streamfield.RequiredString(blockFields, "type", 128)
		if err != nil {
			return err
		}
		if kind != "text" {
			return nil
		}
		textFields, err := block.Object("text")
		if err != nil {
			return err
		}
		text, ok := textFields["text"]
		if !ok {
			return errors.New("pi text content block is missing text")
		}
		return text.CopyString(out)
	})
}

func decodePiCurrentContentBlocks(value providerjson.Value, keepText bool) (Summary, error) {
	if providerjson.IsBoundedNull(value) {
		return Summary{}, errors.New("message content is not an array")
	}
	var writer *piSummaryWriter
	if keepText {
		writer = &piSummaryWriter{hash: sha256.New()}
	}
	if err := value.Array(func(block providerjson.Value) error {
		fields, err := block.Object("type")
		if err != nil {
			return errors.New("message content block is not an object")
		}
		kind, err := streamfield.RequiredString(fields, "type", 128)
		if err != nil {
			return errors.New("message content block type is missing or invalid")
		}
		if kind != "text" {
			return nil
		}
		fields, err = block.Object("text")
		if err != nil {
			return fmt.Errorf("text content block: %w", err)
		}
		text, ok := fields["text"]
		if !ok {
			return errors.New("text content block is invalid")
		}
		if keepText {
			return text.CopyString(writer)
		}
		if _, err := SummarizeString(text); err != nil {
			return errors.New("text content block is invalid")
		}
		return nil
	}); err != nil {
		return Summary{}, err
	}
	if !keepText {
		return Summary{seen: true, digest: sha256.Sum256(nil)}, nil
	}
	return writer.summary(), nil
}

func Summarize(content providerjson.Value, keepText bool) (Summary, error) {
	if plain, err := SummarizeString(content); err == nil {
		return plain, nil
	}
	return decodePiCurrentContentBlocks(content, keepText)
}

func (summary Summary) Seen() bool     { return summary.seen }
func (summary Summary) Nonblank() bool { return summary.nonblank }
func (summary Summary) Len() int64     { return summary.length }
