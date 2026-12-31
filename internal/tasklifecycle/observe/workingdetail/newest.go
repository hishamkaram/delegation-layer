// Package workingdetail says in one line what a working task does right now, or
// what a starting task warns about.
// It reads what the provider printed last, so it helps a person and proves
// nothing about the task.
package workingdetail

import (
	"bytes"
	"strings"
	"unicode"

	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

// maxBytes bounds the line shown to a person.
const maxBytes = 256

// follow reads whole lines of output in order.
func follow(output []byte, converter display.Converter) (progress, error) {
	now := progress{texts: map[string]string{}, tools: map[string]display.Tool{}}
	for len(output) > 0 {
		line, rest, finished := bytes.Cut(output, []byte{'\n'})
		if !finished {
			break
		}
		output = rest
		if err := converter.Line(providerjson.Value{Reader: bytes.NewReader(line), End: int64(len(line))}, now.add); err != nil {
			return progress{}, err
		}
	}
	return now, nil
}

// step is one item that is still worth showing.
type step struct{ item, text string }

// progress keeps the items in the order in which they last changed.
type progress struct {
	steps   []step
	texts   map[string]string
	tools   map[string]display.Tool
	warning string
}

func (p *progress) add(output display.Output) error {
	switch output.Kind {
	case display.KindText:
		text := output.Text
		if text.Mode == display.Replace && text.Part == 1 {
			p.texts[text.Item] = ""
		}
		p.texts[text.Item] += text.Text
		p.change(text.Item, lastLine(p.texts[text.Item]))
	case display.KindTool:
		tool := output.Tool.After(p.tools[output.Tool.Item])
		p.tools[tool.Item] = tool
		switch {
		case tool.Status != display.Running:
			p.change(tool.Item, "")
		case tool.Summary == "":
			p.change(tool.Item, tool.Name)
		default:
			p.change(tool.Item, tool.Name+": "+tool.Summary)
		}
	case display.KindNotice:
		if output.Notice.Level == display.Warning {
			p.warning = output.Notice.Text
		}
	case display.KindUnknown, display.KindUnreadable:
	}
	return nil
}

// change moves an item to the end. An item without text is over.
func (p *progress) change(item, text string) {
	for index, known := range p.steps {
		if known.item == item {
			p.steps = append(p.steps[:index], p.steps[index+1:]...)
			break
		}
	}
	if text != "" {
		p.steps = append(p.steps, step{item: item, text: text})
	}
}

// newestWarning is what holds a task that starts, if anything does.
func (p *progress) newestWarning() string { return plain(p.warning) }

// newestStep is the last thing among the running tools and the text. It is
// empty when the output shows neither.
func (p *progress) newestStep() string {
	if len(p.steps) == 0 {
		return ""
	}
	return plain(p.steps[len(p.steps)-1].text)
}

func lastLine(text string) string {
	text = strings.TrimSpace(text)
	return text[strings.LastIndexByte(text, '\n')+1:]
}

// plain makes one short line that cannot control a terminal.
func plain(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return ' '
		}
		return r
	}, text)
	text, _ = display.Shorten(strings.Join(strings.Fields(text), " "), maxBytes)
	return text
}
