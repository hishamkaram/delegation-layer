package display

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

func jsonString(t *testing.T, text string) providerjson.Value {
	t.Helper()
	data, err := json.Marshal(text)
	if err != nil {
		t.Fatal(err)
	}
	return providerjson.Value{Reader: strings.NewReader(string(data)), End: int64(len(data))}
}

func TestTextOfAnyLengthIsSentInWholeCharacters(t *testing.T) {
	for name, text := range map[string]string{
		"empty": "", "short": "hello", "exactly one part": strings.Repeat("x", MaxTextBytes),
		"one byte more": strings.Repeat("x", MaxTextBytes+1), "wide characters": "x" + strings.Repeat("€", MaxTextBytes),
	} {
		var joined strings.Builder
		parts, more := 0, true
		err := EmitText(jsonString(t, text), "item", Replace, func(output Output) error {
			part := output.Text
			if parts++; output.Kind != KindText || part.Part != parts || !more || len(part.Text) > MaxTextBytes || !strings.HasPrefix(text[joined.Len():], part.Text) {
				t.Fatalf("%s: part %d %+v", name, parts, part.Part)
			}
			more = part.More
			joined.WriteString(part.Text)
			return nil
		})
		if err != nil || joined.String() != text || more || parts != max(1, (len(text)+MaxTextBytes-1)/MaxTextBytes) && name != "wide characters" {
			t.Errorf("%s: %d parts, %d of %d bytes, more=%v, %v", name, parts, joined.Len(), len(text), more, err)
		}
	}
}

func TestTailSaysWhatItLeftOut(t *testing.T) {
	wide := strings.Repeat("€", MaxTextBytes)
	tailOf := func(texts ...string) *ToolOutput {
		t.Helper()
		var tail Tail
		for _, text := range texts {
			if err := tail.Add(jsonString(t, text)); err != nil {
				t.Fatal(err)
			}
		}
		return tail.Output()
	}
	tail := tailOf("first", wide)
	if !tail.Truncated || tail.Bytes != int64(len("first")+len(wide)) || len(tail.Tail) > MaxTextBytes || len(tail.Tail) < MaxTextBytes-3 || !strings.HasSuffix(wide, tail.Tail) || !strings.HasPrefix(tail.Tail, "€") {
		t.Fatalf("tail of %d bytes: %d kept, %v", len(wide), len(tail.Tail), tail.Truncated)
	}
	for length := 2 * MaxTextBytes / 3; length < 2*MaxTextBytes/3+100; length++ {
		if tail = tailOf(strings.Repeat("€", length)); !utf8.ValidString(tail.Tail) || len(tail.Tail) > MaxTextBytes || !tail.Truncated {
			t.Fatalf("tail of %d characters is %d bytes and starts with % x", length, len(tail.Tail), tail.Tail[:3])
		}
	}
	if tail = tailOf("al", "l"); *tail != (ToolOutput{Tail: "all", Bytes: 3}) {
		t.Fatalf("short tail %+v", tail)
	}
}

func TestHeadSaysThatItLeftSomethingOut(t *testing.T) {
	wide := strings.Repeat("€", MaxTextBytes)
	head, truncated, err := Head(jsonString(t, wide), 100)
	if err != nil || !truncated || head != strings.Repeat("€", 33) {
		t.Fatalf("head %q %v %v", head, truncated, err)
	}
	if head, truncated, err = Head(jsonString(t, "all"), 3); err != nil || truncated || head != "all" {
		t.Fatalf("short head %q %v %v", head, truncated, err)
	}
}

type brokenReader struct{ err error }

func (r brokenReader) ReadAt([]byte, int64) (int, error) { return 0, r.err }

func TestALineThatCannotBeConvertedIsToldApartFromAFailedRead(t *testing.T) {
	converter := Converter{Convert: func(line providerjson.Value, _ Emit) error {
		_, err := line.String(10)
		return err
	}}
	var got []Output
	keep := func(output Output) error { got = append(got, output); return nil }
	line := providerjson.Value{Reader: strings.NewReader("xx{]"), Start: 2, End: 4}
	if err := converter.Line(line, keep); err != nil || len(got) != 1 || got[0].Kind != KindUnreadable || got[0].Unreadable.Offset != 2 || got[0].Unreadable.Length != 2 || got[0].Unreadable.Reason == "" {
		t.Fatalf("damaged line: %+v %v", got, err)
	}
	broken := errors.New("disk")
	if err := converter.Line(providerjson.Value{Reader: brokenReader{broken}, End: 2}, keep); !errors.Is(err, broken) || len(got) != 1 {
		t.Fatalf("failed read: %+v %v", got, err)
	}
}
