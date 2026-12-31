package guided

import (
	"bytes"
	"fmt"
	"io"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/provider/answers"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp/messageid"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// Part is one selected message and the size of its text.
type Part struct {
	Message
	Size     int64
	nonblank bool
}

// Parts measures the selected messages during one replay.
type Parts struct {
	parts   []Part
	places  map[messageid.ID]int64
	current int
	// repeated means a selected message shares its ID with another one, so its
	// boundary cannot be trusted.
	repeated bool
}

// Measure prepares to measure messages, which are in run order.
func Measure(messages []Message) *Parts {
	parts := &Parts{current: -1, places: make(map[messageid.ID]int64, len(messages))}
	for _, message := range messages {
		if _, taken := parts.places[message.ID]; taken {
			parts.repeated = true
		}
		parts.parts = append(parts.parts, Part{Message: message})
		parts.places[message.ID] = message.Run
	}
	return parts
}

// Start observes the start of the message at place run.
func (p *Parts) Start(run int64, id messageid.ID) {
	if p == nil {
		return
	}
	if place, selected := p.places[id]; selected && place != run {
		p.repeated = true
	}
	p.current = slices.IndexFunc(p.parts, func(part Part) bool { return part.Run == run })
}

// Text observes text of the current message.
func (p *Parts) Text(text []byte) {
	if p == nil || p.current < 0 {
		return
	}
	part := &p.parts[p.current]
	part.Size += int64(len(text))
	part.nonblank = part.nonblank || len(bytes.TrimSpace(text)) > 0
}

// Repeated reports whether the message boundaries are ambiguous.
func (p *Parts) Repeated() bool { return p.repeated }

// Nonblank returns the selected messages that say something.
func (p *Parts) Nonblank() []Part {
	return slices.DeleteFunc(slices.Clone(p.parts), func(part Part) bool { return !part.nonblank })
}

// Writer streams measured messages. One stays byte-exact; several use the format
// of package answers. The first answers the brief, and OpenCode had read
// guidance before it wrote each later one.
type Writer struct {
	out      io.Writer
	parts    []Part
	sections *answers.Sections
	run      int64
	// next is the first message not finished; missing is what it still lacks.
	next    int
	started bool
	missing int64
}

// NewWriter prepares to write parts to out.
func NewWriter(out io.Writer, parts []Part) *Writer { return &Writer{out: out, parts: parts} }

// Start observes the start of the message at place run.
func (w *Writer) Start(run int64) {
	if w != nil {
		w.run = run
	}
}

// Write takes text of the current message and skips one that is not selected.
func (w *Writer) Write(text []byte) (int, error) {
	if w.started && w.parts[w.next].Run != w.run {
		if err := w.finishPart(); err != nil {
			return 0, err
		}
	}
	if w.next >= len(w.parts) || w.parts[w.next].Run != w.run {
		return len(text), nil
	}
	if !w.started {
		if err := w.startPart(); err != nil {
			return 0, err
		}
	}
	if int64(len(text)) > w.missing {
		return 0, w.unstable()
	}
	n, err := w.target().Write(text)
	w.missing -= int64(n)
	return n, err
}

// Finish ends the last message. Every message must have its measured size.
func (w *Writer) Finish() error {
	if w.started {
		if err := w.finishPart(); err != nil {
			return err
		}
	}
	if w.next != len(w.parts) {
		return w.unstable()
	}
	return nil
}

func (w *Writer) target() io.Writer {
	if w.sections != nil {
		return w.sections
	}
	return w.out
}

func (w *Writer) startPart() error {
	w.started, w.missing = true, w.parts[w.next].Size
	if len(w.parts) == 1 {
		return nil
	}
	origin := answers.Guidance
	if w.next == 0 {
		origin = answers.Caller
		sections, err := answers.Begin(w.out)
		if err != nil {
			return err
		}
		w.sections = sections
	}
	return w.sections.Open(int64(w.next), origin, w.missing)
}

func (w *Writer) finishPart() error {
	if w.missing != 0 {
		return w.unstable()
	}
	w.started = false
	w.next++
	if w.sections == nil {
		return nil
	}
	return w.sections.Close()
}

func (w *Writer) unstable() error {
	return fmt.Errorf("%w: OpenCode ACP replay was not deterministic", task.ErrEvidenceFault)
}
