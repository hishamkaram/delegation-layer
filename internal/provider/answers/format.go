// Package answers owns the result format of a turn that gave several answers.
//
// One answer is the task's exact result. Several answers become one section
// each, in order, so none is lost and each names what it responds to. A section
// states its byte count, so answer text that looks like a header stays text.
//
// Recorded Claude and CCR tasks pin this layout in their predicate contracts.
// Their bytes must never change; a different layout needs new predicates.
package answers

import (
	"errors"
	"fmt"
	"io"
)

const preamble = "[delegate responses v1]\n"

// Origin names what one answer responds to.
type Origin string

const (
	// Caller marks the answer to the task's own brief.
	Caller Origin = "caller"
	// TaskNotification marks an answer to a background notification.
	TaskNotification Origin = "task-notification"
	// Guidance marks an answer to guidance sent while the task was running.
	Guidance Origin = "guidance"
)

// Known reports whether the format defines the origin.
func (o Origin) Known() bool {
	return o == Caller || o == TaskNotification || o == Guidance
}

// Answer is one complete answer held in memory. The provider decides which of
// its messages are answers; the format keeps every one, including empty text.
type Answer struct {
	Origin Origin
	Text   string
}

// Write publishes a turn's answers in order. A single answer is written
// byte-exact without sections; several are numbered by their position.
func Write(out io.Writer, list []Answer) error {
	for _, answer := range list {
		if !answer.Origin.Known() {
			return fmt.Errorf("unknown answer origin %q", answer.Origin)
		}
	}
	switch len(list) {
	case 0:
		return errors.New("a result needs at least one answer")
	case 1:
		return writeText(out, list[0].Text)
	}
	sections, err := Begin(out)
	if err != nil {
		return err
	}
	for index, answer := range list {
		if err = sections.Append(int64(index), answer.Origin, int64(len(answer.Text)), func(body io.Writer) error {
			return writeText(body, answer.Text)
		}); err != nil {
			return err
		}
	}
	return nil
}

// Sections streams several answers without holding them in memory. The caller
// has already established that the turn gave more than one. A caller that is
// handed the text uses Open, Write and Close; one that fetches it uses Append.
type Sections struct {
	out  io.Writer
	next int64
	// missing is how many declared bytes the open section still lacks.
	missing int64
}

// Begin starts a result of several answers.
func Begin(out io.Writer) (*Sections, error) {
	if err := writeText(out, preamble); err != nil {
		return nil, err
	}
	return &Sections{out: out}, nil
}

// Append writes one section. index is the provider's own answer number, which
// must increase but may skip messages that were not answers. copyBody must
// write exactly size bytes. After an error the result is unusable.
func (s *Sections) Append(index int64, origin Origin, size int64, copyBody func(io.Writer) error) error {
	if err := s.Open(index, origin, size); err != nil {
		return err
	}
	if err := copyBody(s); err != nil {
		return err
	}
	return s.Close()
}

// Open starts one section, whose size bytes follow through Write.
func (s *Sections) Open(index int64, origin Origin, size int64) error {
	if index < s.next {
		return fmt.Errorf("answer index %d is out of order", index)
	}
	if !origin.Known() {
		return fmt.Errorf("unknown answer origin %q", origin)
	}
	s.next, s.missing = index+1, size
	return writeText(s.out, fmt.Sprintf("[delegate response result_index=%d origin=%s bytes=%d]\n", index, origin, size))
}

// Write adds text to the open section.
func (s *Sections) Write(data []byte) (int, error) {
	n, err := s.out.Write(data)
	s.missing -= int64(n)
	return n, err
}

// Close ends the open section, which must have its declared size.
func (s *Sections) Close() error {
	if s.missing != 0 {
		return fmt.Errorf("answer %d misses %d of its declared bytes", s.next-1, s.missing)
	}
	return writeText(s.out, "\n")
}

// writeText uses only Write: io.WriteString would pass by a sink that wraps
// another writer and guards or counts in Write alone.
func writeText(out io.Writer, text string) error {
	n, err := out.Write([]byte(text))
	if err == nil && n != len(text) {
		return io.ErrShortWrite
	}
	return err
}
