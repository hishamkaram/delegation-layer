// Package token scans a bounded range of native evidence and decodes JSON tokens.
package token

import (
	"bufio"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/providerjson/fieldfault"
	"github.com/hishamkaram/delegation-layer/internal/providerjson/internal/stream"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func New(reader io.ReaderAt, start, end int64) *Cursor {
	size := int(min(max(end-start, utf8.UTFMax), stream.BufferSize))
	return &Cursor{r: bufio.NewReaderSize(io.NewSectionReader(reader, start, end-start), size), size: size, pos: start, end: end}
}

func (c *Cursor) Position() int64 { return c.pos }

type Cursor struct {
	r *bufio.Reader
	// size bounds both buffers. Most ranges are short, so a buffer never
	// exceeds the range, whose decoded text cannot be longer than its source.
	size     int
	decoded  []byte
	pos, end int64
	failure  error
}

func (c *Cursor) fault() error { return &fieldfault.FieldError{Code: "malformed_json", Offset: c.pos} }

// The extent came from the captured stream. Running out before its end
// is an I/O failure even when the available prefix is a complete token.
func (c *Cursor) readFailure(err error, required bool) error {
	if !prooferr.ExactCause(err, io.EOF) {
		return err
	}
	if c.pos < c.end {
		return io.ErrUnexpectedEOF
	}
	if required {
		return c.fault()
	}
	return nil
}

func (c *Cursor) Take() (byte, error) {
	if c.failure != nil {
		return 0, c.failure
	}
	b, err := c.r.ReadByte()
	if err == nil {
		c.pos++
		return b, nil
	}
	return 0, c.readFailure(err, true)
}

func (c *Cursor) Peek() byte {
	c.Space()
	return c.peekRaw()
}

func (c *Cursor) Space() {
	for strings.ContainsRune(" \t\r\n", rune(c.peekRaw())) {
		if _, err := c.Take(); err != nil {
			c.failure = err
			return
		}
	}
}

func (c *Cursor) Expect(want byte) error {
	c.Space()
	b, err := c.Take()
	if err != nil {
		return err
	}
	if b != want {
		return c.fault()
	}
	return nil
}

func (c *Cursor) Finish() error {
	c.Space()
	if c.failure != nil || c.pos == c.end {
		return c.failure
	}
	return c.fault()
}

func (c *Cursor) Separator(end byte) (byte, error) {
	c.Space()
	b, err := c.Take()
	if err != nil {
		return 0, err
	}
	if b != end && b != ',' {
		return 0, c.fault()
	}
	return b, nil
}

func (c *Cursor) Literal(s string) error {
	for i := range s {
		b, err := c.Take()
		if err != nil {
			return err
		}
		if b != s[i] {
			return c.fault()
		}
	}
	return nil
}

func (c *Cursor) Number() error {
	if c.Peek() == '-' {
		if _, err := c.Take(); err != nil {
			return err
		}
	}
	b, err := c.Take()
	if err != nil {
		return err
	}
	if b < '0' || b > '9' {
		return c.fault()
	}
	if b != '0' {
		if err = c.digits(false); err != nil {
			return err
		}
	}
	if b = c.peekRaw(); b == '.' {
		if _, err = c.Take(); err != nil {
			return err
		}
		if err = c.digits(true); err != nil {
			return err
		}
	}
	return c.exponent()
}

func (c *Cursor) exponent() error {
	b := c.peekRaw()
	if b != 'e' && b != 'E' {
		return c.failure
	}
	if _, err := c.Take(); err != nil {
		return err
	}
	if b = c.peekRaw(); b == '+' || b == '-' {
		if _, err := c.Take(); err != nil {
			return err
		}
	}
	return c.digits(true)
}

func (c *Cursor) peekRaw() byte {
	// Peek consumes a buffered read error. Preserve the first failure instead
	// of letting the next token retry the read and erase it.
	if c.failure != nil {
		return 0
	}
	b, err := c.r.Peek(1)
	if err != nil {
		c.failure = c.readFailure(err, false)
		return 0
	}
	return b[0]
}

func (c *Cursor) digits(required bool) error {
	count := 0
	for {
		b := c.peekRaw()
		if b < '0' || b > '9' {
			break
		}
		if _, err := c.Take(); err != nil {
			return err
		}
		count++
	}
	if c.failure != nil {
		return c.failure
	}
	if required && count == 0 {
		return c.fault()
	}
	return nil
}

func (c *Cursor) StringValue(emit func([]byte) error) error {
	if err := c.Expect('"'); err != nil {
		return err
	}
	n := 0
	flush := func() error { err := emitStringChunk(emit, c.decoded[:n]); n = 0; return err }
	emitASCII := func(data []byte) error {
		if err := flush(); err != nil {
			return err
		}
		return emitStringChunk(emit, data)
	}
	for {
		advanced, err := c.asciiChunk(emitASCII)
		if err != nil {
			return err
		}
		if advanced {
			continue
		}
		r, done, err := c.nextStringRune()
		if err != nil {
			return err
		}
		if done {
			return flush()
		}
		if c.decoded == nil {
			c.decoded = make([]byte, c.size)
		}
		if n+utf8.UTFMax > len(c.decoded) {
			if err = flush(); err != nil {
				return err
			}
		}
		n += utf8.EncodeRune(c.decoded[n:], r)
	}
}

// asciiChunk consumes a validated ASCII run directly from the bounded reader
// buffer. Opaque strings need no copy, and answer writes stay within stream.BufferSize.
func (c *Cursor) asciiChunk(emit func([]byte) error) (bool, error) {
	if _, err := c.r.Peek(1); err != nil {
		return false, c.readFailure(err, true)
	}
	data, err := c.r.Peek(c.r.Buffered())
	if err != nil {
		return false, err
	}
	n := asciiPrefix(data)
	if n == 0 {
		return false, nil
	}
	if err = emitStringChunk(emit, data[:n]); err != nil {
		return false, err
	}
	if _, err = c.r.Discard(n); err != nil {
		return false, err
	}
	c.pos += int64(n)
	return true, nil
}

func asciiPrefix(data []byte) int {
	for i, b := range data {
		if b < 0x20 || b >= utf8.RuneSelf || b == '"' || b == '\\' {
			return i
		}
	}
	return len(data)
}

func (c *Cursor) nextStringRune() (rune, bool, error) {
	b, err := c.Take()
	if err != nil {
		return 0, false, err
	}
	if b == '"' {
		return 0, true, nil
	}
	if b < 0x20 {
		return 0, false, c.fault()
	}
	r, err := c.stringRune(b)
	return r, false, err
}

func emitStringChunk(emit func([]byte) error, data []byte) error {
	if emit == nil || len(data) == 0 {
		return nil
	}
	return emit(data)
}

func (c *Cursor) stringRune(b byte) (rune, error) {
	if b == '\\' {
		return c.escape()
	}
	if b < utf8.RuneSelf {
		return rune(b), nil
	}
	return c.rune(b)
}

func (c *Cursor) rune(first byte) (rune, error) {
	var raw [utf8.UTFMax]byte
	raw[0] = first
	n := 1
	for !utf8.FullRune(raw[:n]) && n < len(raw) {
		b, err := c.Take()
		if err != nil {
			return 0, err
		}
		raw[n] = b
		n++
	}
	r, size := utf8.DecodeRune(raw[:n])
	if r == utf8.RuneError && size == 1 {
		return 0, c.fault()
	}
	return r, nil
}

func (c *Cursor) escape() (rune, error) {
	b, err := c.Take()
	if err != nil {
		return 0, err
	}
	switch b {
	case '"', '\\', '/':
		return rune(b), nil
	case 'b':
		return '\b', nil
	case 'f':
		return '\f', nil
	case 'n':
		return '\n', nil
	case 'r':
		return '\r', nil
	case 't':
		return '\t', nil
	case 'u':
		return c.unicode()
	default:
		return 0, c.fault()
	}
}

func (c *Cursor) hex() (rune, error) {
	var r rune
	for range 4 {
		b, err := c.Take()
		if err != nil {
			return 0, err
		}
		r *= 16
		switch {
		case b >= '0' && b <= '9':
			r += rune(b - '0')
		case b >= 'a' && b <= 'f':
			r += rune(b - 'a' + 10)
		case b >= 'A' && b <= 'F':
			r += rune(b - 'A' + 10)
		default:
			return 0, c.fault()
		}
	}
	return r, nil
}

func (c *Cursor) unicode() (rune, error) {
	r, err := c.hex()
	if err != nil {
		return 0, err
	}
	if r >= 0xdc00 && r <= 0xdfff {
		return 0, c.fault()
	}
	if r < 0xd800 || r > 0xdbff {
		return r, nil
	}
	if err = c.Literal(`\u`); err != nil {
		return 0, err
	}
	low, err := c.hex()
	if err != nil {
		return 0, err
	}
	if low < 0xdc00 || low > 0xdfff {
		return 0, c.fault()
	}
	return 0x10000 + (r-0xd800)*0x400 + (low - 0xdc00), nil
}
