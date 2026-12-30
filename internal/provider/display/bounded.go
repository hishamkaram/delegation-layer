package display

import (
	"io"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

// EmitText sends a JSON string of any length as parts of at most MaxTextBytes.
func EmitText(value providerjson.Value, item string, mode Mode, emit Emit) error {
	parts := textParts{item: item, mode: mode, emit: emit}
	if err := value.CopyString(&parts); err != nil {
		return err
	}
	return parts.send(len(parts.held), false)
}

type textParts struct {
	item string
	mode Mode
	emit Emit
	sent int
	held []byte
}

// Write sends a part only when more text follows it, so More is always right.
func (p *textParts) Write(data []byte) (int, error) {
	p.held = append(p.held, data...)
	for len(p.held) > MaxTextBytes {
		if err := p.send(boundary(p.held, MaxTextBytes), true); err != nil {
			return 0, err
		}
	}
	return len(data), nil
}

func (p *textParts) send(length int, more bool) error {
	p.sent++
	text := Text{Item: p.item, Mode: p.mode, Part: p.sent, More: more, Text: string(p.held[:length])}
	p.held = append(p.held[:0], p.held[length:]...)
	return p.emit(Output{Kind: KindText, Text: &text})
}

// boundary returns the largest length up to limit that splits no character.
func boundary(data []byte, limit int) int {
	for length := limit; length > limit-utf8.UTFMax && length > 0; length-- {
		if utf8.RuneStart(data[length]) {
			return length
		}
	}
	return limit
}

// Tail keeps the last MaxTextBytes of JSON strings of any length, joined.
type Tail struct {
	held  []byte
	total int64
}

func (t *Tail) Add(value providerjson.Value) error { return value.CopyString(tailWriter{t}) }

func (t *Tail) Output() *ToolOutput {
	start := max(len(t.held)-MaxTextBytes, 0)
	// What was dropped, here or while writing, can end inside a character.
	for t.total > int64(len(t.held)-start) && start < len(t.held) && !utf8.RuneStart(t.held[start]) {
		start++
	}
	return &ToolOutput{Tail: string(t.held[start:]), Bytes: t.total, Truncated: t.total > int64(len(t.held)-start)}
}

type tailWriter struct{ tail *Tail }

func (w tailWriter) Write(data []byte) (int, error) {
	w.tail.total += int64(len(data))
	w.tail.held = append(w.tail.held, data...)
	if len(w.tail.held) > 2*MaxTextBytes {
		w.tail.held = append(w.tail.held[:0], w.tail.held[len(w.tail.held)-MaxTextBytes:]...)
	}
	return len(data), nil
}

// Head keeps the first limit bytes of a JSON string of any length.
func Head(value providerjson.Value, limit int) (text string, truncated bool, err error) {
	head := headWriter{limit: limit}
	if err = value.CopyString(&head); err != nil {
		return "", false, err
	}
	text, truncated = Shorten(string(head.held), limit)
	return text, truncated, nil
}

// HeadJSON keeps the first limit bytes of any JSON value as it was written.
func HeadJSON(value providerjson.Value, limit int) (text string, truncated bool, err error) {
	head := make([]byte, min(value.End-value.Start, int64(limit)+1))
	if _, err = io.ReadFull(io.NewSectionReader(value.Reader, value.Start, int64(len(head))), head); err != nil {
		return "", false, err
	}
	text, truncated = Shorten(string(head), limit)
	return text, truncated, nil
}

// Shorten cuts text to at most limit bytes and splits no character.
func Shorten(text string, limit int) (shortened string, truncated bool) {
	if len(text) <= limit {
		return text, false
	}
	return text[:boundary([]byte(text[:limit+1]), limit)], true
}

type headWriter struct {
	held  []byte
	limit int
}

func (h *headWriter) Write(data []byte) (int, error) {
	if room := h.limit + 1 - len(h.held); room > 0 {
		h.held = append(h.held, data[:min(room, len(data))]...)
	}
	return len(data), nil
}
