// Package providerjson reads selected fields from native JSON evidence without
// retaining opaque payloads. Readers and their lifetimes belong to the caller.
package providerjson

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/providerjson/fieldfault"
	"github.com/hishamkaram/delegation-layer/internal/providerjson/internal/memberkey"
	"github.com/hishamkaram/delegation-layer/internal/providerjson/internal/token"
)

const maxDepth = 10000

// Value is a range in a caller-owned, callback-scoped reader.
type Value struct {
	Reader     io.ReaderAt
	Start, End int64
}

type cursor struct{ *token.Cursor }

func (v Value) cursor() *cursor {
	return &cursor{Cursor: token.New(v.Reader, v.Start, v.End)}
}

func (v Value) Validate() error {
	if err := v.valid(); err != nil {
		return err
	}
	c := v.cursor()
	if err := c.value(0); err != nil {
		return err
	}
	return c.Finish()
}

// ValidateUniqueKeys validates the complete JSON value and rejects duplicate
// object keys, including case-folded aliases, at every nesting level. The
// ordinary Object method intentionally skips duplicate opaque extensions for
// historical predicates; current contracts that require strict key identity
// opt into this separate validation pass.
func (v Value) ValidateUniqueKeys() error {
	if err := v.valid(); err != nil {
		return err
	}
	c := v.cursor()
	if err := c.uniqueValue(0); err != nil {
		return err
	}
	return c.Finish()
}

// Object selects only named fields. Unknown members are validated and skipped.
// Duplicate selected names (including case aliases) are ambiguous and rejected.
func (v Value) Object(names ...string) (map[string]Value, error) {
	if err := v.valid(); err != nil {
		return nil, err
	}
	c := v.cursor()
	fields := make(map[string]Value, len(names))
	if err := c.Expect('{'); err != nil {
		return nil, err
	}
	if c.Peek() == '}' {
		if _, err := c.Take(); err != nil {
			return nil, err
		}
		return fields, c.Finish()
	}
	for {
		key, complete, field, err := c.member(v.Reader)
		if err != nil {
			return nil, err
		}
		if complete {
			if err = selectField(fields, names, key, field); err != nil {
				return nil, err
			}
		}
		b, err := c.Separator('}')
		if err != nil {
			return nil, err
		}
		if b == '}' {
			break
		}
	}
	return fields, c.Finish()
}

func selectField(fields map[string]Value, names []string, key string, field Value) error {
	for _, name := range names {
		if !strings.EqualFold(key, name) {
			continue
		}
		if _, exists := fields[name]; exists || key != name {
			return &fieldfault.FieldError{Code: "duplicate_control_field", Offset: field.Start, Field: name}
		}
		fields[name] = field
	}
	return nil
}

func (c *cursor) member(reader io.ReaderAt) (string, bool, Value, error) {
	key, complete, err := memberkey.Read(c.Cursor)
	if err != nil {
		return "", false, Value{}, err
	}
	if err = c.Expect(':'); err != nil {
		return "", false, Value{}, err
	}
	c.Space()
	start := c.Position()
	if err = c.value(0); err != nil {
		return "", false, Value{}, err
	}
	return key, complete, Value{Reader: reader, Start: start, End: c.Position()}, nil
}

// Array visits one element at a time, retaining no element list.
func (v Value) Array(visit func(Value) error) error {
	if err := v.valid(); err != nil {
		return err
	}
	c := v.cursor()
	if err := c.Expect('['); err != nil {
		return err
	}
	if c.Peek() == ']' {
		if _, err := c.Take(); err != nil {
			return err
		}
		return c.Finish()
	}
	for {
		c.Space()
		start := c.Position()
		if err := c.value(0); err != nil {
			return err
		}
		if err := visit(Value{Reader: v.Reader, Start: start, End: c.Position()}); err != nil {
			return err
		}
		b, err := c.Separator(']')
		if err != nil {
			return err
		}
		if b == ']' {
			return c.Finish()
		}
	}
}

// String decodes a bounded control field. Answer text uses CopyString instead.
func (v Value) String(limit int) (string, error) {
	var b strings.Builder
	err := v.CopyString(writerFunc(func(p []byte) (int, error) {
		if len(p) > limit-b.Len() {
			return 0, &fieldfault.FieldError{Code: "control_field_too_large", Offset: v.Start}
		}
		return b.Write(p)
	}))
	return b.String(), err
}

// IsBoundedNull recognizes only a readable null token in the eight-byte
// window used by these record interpreters. It never establishes absence.
func IsBoundedNull(value Value) bool {
	raw, err := value.Raw(8)
	return err == nil && bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// Raw retains a bounded control value; callers must never use it for opaque data.
func (v Value) Raw(limit int) ([]byte, error) {
	if err := v.valid(); err != nil {
		return nil, err
	}
	if v.End-v.Start > int64(limit) {
		return nil, &fieldfault.FieldError{Code: "control_field_too_large", Offset: v.Start}
	}
	b, err := io.ReadAll(io.NewSectionReader(v.Reader, v.Start, v.End-v.Start))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) != v.End-v.Start {
		return nil, io.ErrUnexpectedEOF
	}
	return b, nil
}

func (v Value) CopyString(out io.Writer) error {
	if err := v.valid(); err != nil {
		return err
	}
	if out == nil {
		return errors.New("nil native answer writer")
	}
	c := v.cursor()
	if err := c.StringValue(func(p []byte) error {
		n, err := out.Write(p)
		if err == nil && n != len(p) {
			return io.ErrShortWrite
		}
		return err
	}); err != nil {
		return err
	}
	return c.Finish()
}

func (v Value) Nonblank() (bool, error) {
	found := false
	err := v.CopyString(writerFunc(func(p []byte) (int, error) {
		size := len(p)
		for len(p) > 0 {
			r, n := utf8.DecodeRune(p)
			if !unicode.IsSpace(r) {
				found = true
			}
			p = p[n:]
		}
		return size, nil
	}))
	return found, err
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func (c *cursor) value(depth int) error {
	if depth > maxDepth {
		return &fieldfault.FieldError{Code: "nesting_limit", Offset: c.Position()}
	}
	switch c.Peek() {
	case '"':
		return c.StringValue(nil)
	case '{', '[':
		return c.container(depth)
	case 't':
		return c.Literal("true")
	case 'f':
		return c.Literal("false")
	case 'n':
		return c.Literal("null")
	default:
		return c.Number()
	}
}

func (c *cursor) uniqueValue(depth int) error {
	if depth > maxDepth {
		return &fieldfault.FieldError{Code: "nesting_limit", Offset: c.Position()}
	}
	switch c.Peek() {
	case '{':
		return c.uniqueObject(depth)
	case '[':
		return c.uniqueArray(depth)
	default:
		return c.value(depth)
	}
}

func (c *cursor) uniqueObject(depth int) error {
	if _, err := c.Take(); err != nil {
		return err
	}
	if c.Peek() == '}' {
		_, err := c.Take()
		return err
	}
	var keys memberkey.Distinct
	for {
		if err := keys.Read(c.Cursor); err != nil {
			return err
		}
		if err := c.Expect(':'); err != nil {
			return err
		}
		if err := c.uniqueValue(depth + 1); err != nil {
			return err
		}
		b, err := c.Separator('}')
		if err != nil {
			return err
		}
		if b == '}' {
			return nil
		}
	}
}

func (c *cursor) uniqueArray(depth int) error {
	if _, err := c.Take(); err != nil {
		return err
	}
	if c.Peek() == ']' {
		_, err := c.Take()
		return err
	}
	for {
		if err := c.uniqueValue(depth + 1); err != nil {
			return err
		}
		b, err := c.Separator(']')
		if err != nil {
			return err
		}
		if b == ']' {
			return nil
		}
	}
}

func (c *cursor) container(depth int) error {
	opening, err := c.Take()
	if err != nil {
		return err
	}
	end := byte(']')
	if opening == '{' {
		end = '}'
	}
	if c.Peek() == end {
		_, err = c.Take()
		return err
	}
	for {
		if opening == '{' {
			if err = c.StringValue(nil); err != nil {
				return err
			}
			if err = c.Expect(':'); err != nil {
				return err
			}
		}
		if err = c.value(depth + 1); err != nil {
			return err
		}
		b, e := c.Separator(end)
		if e != nil {
			return e
		}
		if b == end {
			return nil
		}
	}
}

func (v Value) valid() error {
	if v.Reader == nil || v.Start < 0 || v.End < v.Start {
		return &fieldfault.FieldError{Code: "missing_or_invalid_value", Offset: max(v.Start, 0)}
	}
	return nil
}
