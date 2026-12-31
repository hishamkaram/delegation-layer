// Package messageid identifies the root messages of an ACP prompt without
// keeping their native IDs.
package messageid

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/providerjson/fieldfault"
)

// ID is the bounded identity of one decoded root messageId: the SHA-256 and
// byte length of its decoded string. Equivalent JSON escapes of one string
// have one identity; no ID bytes are retained.
type ID struct {
	length int64
	sum    [sha256.Size]byte
}

// State classifies the messageId member of one root chunk.
type State int

const (
	// Absent is a missing or null messageId.
	Absent State = iota + 1
	// Malformed is a duplicated or nonstring, nonnull messageId.
	Malformed
	// Present is a string messageId, including the empty string.
	Present
)

// Decode streams the decoded messageId of update into SHA-256 without a length
// cap, trimming, or interpretation. A syntax or duplicate field fault is
// malformed metadata; any other failure is an evidence read fault returned to
// the caller.
func Decode(update providerjson.Value) (ID, State, error) {
	fields, err := update.Object("messageId")
	if err != nil {
		return fault(err)
	}
	value, ok := fields["messageId"]
	if !ok {
		return ID{}, Absent, nil
	}
	if value.End-value.Start == int64(len("null")) {
		raw, rawErr := value.Raw(len("null"))
		if rawErr != nil {
			return fault(rawErr)
		}
		if string(raw) == "null" {
			return ID{}, Absent, nil
		}
	}
	digest := sha256.New()
	counted := &countingWriter{out: digest}
	if err = value.CopyString(counted); err != nil {
		return fault(err)
	}
	id := ID{length: counted.length}
	digest.Sum(id.sum[:0])
	return id, Present, nil
}

func fault(err error) (ID, State, error) {
	var field *fieldfault.FieldError
	if errors.As(err, &field) {
		return ID{}, Malformed, nil
	}
	return ID{}, 0, fmt.Errorf("reading OpenCode ACP messageId: %w", err)
}

// countingWriter counts the decoded bytes written through it.
type countingWriter struct {
	out    io.Writer
	length int64
}

func (w *countingWriter) Write(p []byte) (int, error) {
	n, err := w.out.Write(p)
	w.length += int64(n)
	return n, err
}
