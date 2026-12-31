package workingdetail

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/providerjson/fieldfault"
)

// toy reads "+item text" as appended text, "=item text" as replaced text,
// "> item text" as a running tool, "? item text" as one without its name,
// "< item" as a finished one and "!level text" as a notice of that level.
var toy = display.Converter{Convert: func(line providerjson.Value, emit display.Emit) error {
	text, err := line.String(1 << 10)
	if err != nil {
		return err
	}
	item, rest, _ := strings.Cut(text[1:], " ")
	switch text[0] {
	case '+':
		return emit(display.Output{Kind: display.KindText, Text: &display.Text{Item: item, Mode: display.Append, Part: 1, Text: rest}})
	case '=':
		return emit(display.Output{Kind: display.KindText, Text: &display.Text{Item: item, Mode: display.Replace, Part: 1, Text: rest}})
	case '>':
		return display.EmitTool(display.Tool{Item: item, Name: "command", Status: display.Running, Summary: rest}, emit)
	case '?':
		return display.EmitTool(display.Tool{Item: item, Status: display.Running, Summary: rest}, emit)
	case '!':
		return emit(display.Output{Kind: display.KindNotice, Notice: &display.Notice{Level: display.Level(item), Text: rest}})
	case '<':
		return display.EmitTool(display.Tool{Item: item, Name: "command", Status: display.Failed, Summary: rest}, emit)
	}
	return &fieldfault.FieldError{Code: "unexpected"}
}}

func TestTheNewestUnfinishedStepIsShown(t *testing.T) {
	for name, test := range map[string]struct {
		lines []string
		want  string
	}{
		"nothing":                       {nil, ""},
		"running command after text":    {[]string{`"=a I look"`, `">1 ls"`}, "command: ls"},
		"text after running command":    {[]string{`">1 sleep 9"`, `"=a I wait"`}, "I wait"},
		"finished command":              {[]string{`"=a I look"`, `">1 ls"`, `"<1 ls"`}, "I look"},
		"other command still runs":      {[]string{`">1 make"`, `">2 ls"`, `"<2 ls"`}, "command: make"},
		"only finished commands":        {[]string{`"<1 ls"`}, ""},
		"tool without a summary":        {[]string{`">1"`}, "command"},
		"name sent only once":           {[]string{`">1"`, `"?1 ls"`, `"?1"`}, "command: ls"},
		"summary repeats the name":      {[]string{`">1"`, `"?1 command"`}, "command"},
		"name never seen":               {[]string{`"?1 ls"`}, "tool: ls"},
		"text in pieces":                {[]string{`"+a I am"`, `"+a  reading"`}, "I am reading"},
		"corrected text":                {[]string{`"+a I am"`, `"=a Done"`}, "Done"},
		"last line of the text":         {[]string{`"=a # Plan\n\nRead the code\n"`}, "Read the code"},
		"damaged line and unknown line": {[]string{`"=a I look"`, `{"cut`, `"~"`}, "I look"},
		"control characters":            {[]string{`">1 a\u001b[31m\u202eb\tc\nd"`}, "command: a [31m b c d"},
	} {
		now, err := follow([]byte(strings.Join(append(test.lines, ""), "\n")), toy)
		if got := now.newestStep(); err != nil || got != test.want {
			t.Errorf("%s: %q %v, want %q", name, got, err, test.want)
		}
	}
}

func TestAnUnfinishedLineIsNotReadYet(t *testing.T) {
	if now, err := follow([]byte("\"=a First\"\n\"=a Second\""), toy); err != nil || now.newestStep() != "First" {
		t.Fatalf("%q %v", now.newestStep(), err)
	}
}

func TestALongLineIsCutBetweenCharacters(t *testing.T) {
	now, err := follow([]byte(`"=a x`+strings.Repeat("é", 300)+"\"\n"), toy)
	if want := "x" + strings.Repeat("é", 127); err != nil || now.newestStep() != want {
		t.Fatalf("%d bytes %v", len(now.newestStep()), err)
	}
}

func TestOnlyWarningsExplainATaskThatStarts(t *testing.T) {
	for name, test := range map[string]struct {
		lines         []string
		warning, step string
	}{
		"nothing":                   {nil, "", ""},
		"work without a warning":    {[]string{`"=a I look"`, `">1 ls"`}, "", "command: ls"},
		"other notices":             {[]string{`"!information loaded"`, `"!error lost"`}, "", ""},
		"newest warning":            {[]string{`"!warning first"`, `"!warning second"`, `"=a I look"`}, "second", "I look"},
		"one plain line":            {[]string{`"!warning asked:\n\u001b[31mSure?"`}, "asked: [31mSure?", ""},
		"warning hides no commands": {[]string{`">1 ls"`, `"!warning asked"`}, "asked", "command: ls"},
	} {
		now, err := follow([]byte(strings.Join(append(test.lines, ""), "\n")), toy)
		if err != nil || now.newestWarning() != test.warning || now.newestStep() != test.step {
			t.Errorf("%s: warning %q step %q %v", name, now.newestWarning(), now.newestStep(), err)
		}
	}
}
