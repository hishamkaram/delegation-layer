package answer

import (
	"errors"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/provider/answers"
)

var errChanged = errors.New("answer text differs from the survey of the same output")

// Publish returns a Text that writes the turn's result to out while the same
// output is read again. survey holds the sections of the first reading, because
// a joined result states each size before the text.
func Publish(out io.Writer, survey []Section) (*Text, error) {
	publish := &publisher{out: out, survey: survey}
	kept := 0
	for _, section := range survey {
		if section.Nonblank {
			kept++
		}
	}
	if kept > 1 {
		joined, err := answers.Begin(out)
		if err != nil {
			return nil, err
		}
		publish.joined = joined
	}
	return &Text{publish: publish}, nil
}

// Close ends the result, which must hold exactly what the survey found.
func (t *Text) Close() error {
	if len(t.sections) != len(t.publish.survey) {
		return errChanged
	}
	for index, section := range t.sections {
		if section != t.publish.survey[index] {
			return errChanged
		}
	}
	return t.publish.closeSection()
}

// publisher leaves blank sections out. One remaining section is the exact
// result, and several are joined.
type publisher struct {
	out    io.Writer
	survey []Section
	joined *answers.Sections
	// written counts the joined sections begun so far.
	written int64
	open    bool
}

func (p *publisher) enter(index int) error {
	if index >= len(p.survey) {
		return errChanged
	}
	if err := p.closeSection(); err != nil {
		return err
	}
	section := p.survey[index]
	if p.joined == nil || !section.Nonblank {
		return nil
	}
	p.open = true
	p.written++
	return p.joined.Open(p.written-1, section.Origin, section.Size)
}

func (p *publisher) closeSection() error {
	if !p.open {
		return nil
	}
	p.open = false
	return p.joined.Close()
}

func (p *publisher) write(index int, data []byte) (int, error) {
	switch {
	case !p.survey[index].Nonblank:
		return len(data), nil
	case p.joined != nil:
		return p.joined.Write(data)
	default:
		return p.out.Write(data)
	}
}
