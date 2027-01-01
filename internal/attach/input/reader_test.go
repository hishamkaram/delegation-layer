package input_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/attach/input"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

const id = "0123456789abcdef0123456789abcdef"

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func pipe(t *testing.T) (*input.Reader, *os.File) {
	t.Helper()
	source, writer, err := os.Pipe()
	must(t, err)
	t.Cleanup(func() {
		must(t, source.Close())
		if closeErr := writer.Close(); closeErr != nil && !errors.Is(closeErr, os.ErrClosed) {
			t.Error(closeErr)
		}
	})
	reader, err := input.NewReader(source)
	must(t, err)
	return reader, writer
}

func file(t *testing.T, content string) *input.Reader {
	t.Helper()
	path := filepath.Join(t.TempDir(), "input")
	must(t, os.WriteFile(path, []byte(content), 0o600))
	source, err := os.Open(path)
	must(t, err)
	t.Cleanup(func() { must(t, source.Close()) })
	reader, err := input.NewReader(source)
	must(t, err)
	return reader
}

// all reads to the end of the input.
func all(t *testing.T, reader *input.Reader) (lines []input.Line) {
	t.Helper()
	for !reader.Ended() {
		line, _, err := reader.Next(t.Context(), time.Second)
		must(t, err)
		if line != nil {
			lines = append(lines, *line)
		}
	}
	return lines
}

func steer(text string) string { return `{"kind":"steer","id":"` + id + `","text":"` + text + `"}` }

// steerOf returns a steer line of this many bytes without its newline.
func steerOf(size int) string { return steer(strings.Repeat("x", size-len(steer("")))) }

func TestMessagesAreReadInTheirPublicForm(t *testing.T) {
	lines := all(t, file(t, steer("go on")+"\n"+
		`{"kind":"reply","id":"`+id+`","request_id":"q1","question_sequence":4,"answers":{"color":["Blue","Red"]},"author":"lead"}`+"\r\n"+
		steer("last, without a newline")))
	if len(lines) != 3 {
		t.Fatalf("%d lines", len(lines))
	}
	for index, line := range lines {
		if line.Err != nil || line.Number != uint64(index+1) || line.Message.ID != id || line.Message.TurnID != "" {
			t.Fatalf("line %d: %+v", index+1, line)
		}
	}
	steered, reply, last := lines[0], lines[1], lines[2]
	if steered.Message.Kind != "steer" || steered.Message.Text != "go on" || steered.Message.Author != "cli" || steered.QuestionSequence != 0 {
		t.Errorf("steer: %+v", steered)
	}
	want := taskinteraction.InteractionMessage{ID: id, Kind: "reply", RequestID: "q1", Answers: map[string][]string{"color": {"Blue", "Red"}}, Author: "lead"}
	if !reflect.DeepEqual(reply.Message, want) || reply.QuestionSequence != 4 {
		t.Errorf("reply: %+v", reply)
	}
	if last.Message.Text != "last, without a newline" {
		t.Errorf("last line: %+v", last.Message)
	}
}

func TestAReplyCanEndAQuestionWithoutAnAnswer(t *testing.T) {
	reply := `{"kind":"reply","id":"` + id + `","request_id":"q1",`
	lines := all(t, file(t, reply+`"action":"decline"}`+"\n"+reply+`"action":"cancel"}`+"\n"+reply+`"answers":{}}`+"\n"))
	if len(lines) != 3 {
		t.Fatalf("%d lines", len(lines))
	}
	for index, action := range []string{"decline", "cancel", ""} {
		if line := lines[index]; line.Err != nil || line.Message.Action != action || line.Message.RequestID != "q1" || len(line.Message.Answers) != 0 {
			t.Errorf("line %d: %+v", index+1, line)
		}
	}
}

func TestALineThatIsNoMessageIsRefusedAndTheNextIsRead(t *testing.T) {
	for name, line := range map[string]string{
		"blank":               "",
		"not JSON":            "hello",
		"null":                "null",
		"array":               "[" + steer("a") + "]",
		"two objects":         steer("a") + steer("b"),
		"unknown field":       `{"kind":"steer","id":"` + id + `","text":"a","urgent":true}`,
		"long unknown field":  `{"kind":"steer","id":"` + id + `","text":"a","` + strings.Repeat("f", 500<<10) + `":true}`,
		"duplicate field":     `{"kind":"steer","id":"` + id + `","text":"a","text":"b"}`,
		"turn of the task":    `{"kind":"steer","id":"` + id + `","text":"a","turn_id":"turn"}`,
		"invalid UTF-8":       steer("a\xffb"),
		"unknown kind":        `{"kind":"stop","id":"` + id + `"}`,
		"no kind":             `{"id":"` + id + `","text":"a"}`,
		"no id":               `{"kind":"steer","text":"a"}`,
		"another id":          `{"kind":"steer","id":"ABC","text":"a"}`,
		"bad author":          `{"kind":"steer","id":"` + id + `","text":"a","author":" lead"}`,
		"reply to no one":     `{"kind":"reply","id":"` + id + `","request_id":"","answers":{"q":["a"]}}`,
		"steer without text":  `{"kind":"steer","id":"` + id + `"}`,
		"steer with answers":  `{"kind":"steer","id":"` + id + `","text":"a","answers":{}}`,
		"steer with action":   `{"kind":"steer","id":"` + id + `","text":"a","action":"decline"}`,
		"reply with both":     `{"kind":"reply","id":"` + id + `","request_id":"q","answers":{},"action":"decline"}`,
		"unknown action":      `{"kind":"reply","id":"` + id + `","request_id":"q","action":"ignore"}`,
		"empty action":        `{"kind":"reply","id":"` + id + `","request_id":"q","action":""}`,
		"steer to question":   `{"kind":"steer","id":"` + id + `","text":"a","question_sequence":4}`,
		"reply to question 0": `{"kind":"reply","id":"` + id + `","request_id":"q","question_sequence":0,"answers":{"q":["a"]}}`,
		"steer with request":  `{"kind":"steer","id":"` + id + `","text":"a","request_id":""}`,
		"reply with text":     `{"kind":"reply","id":"` + id + `","request_id":"q","answers":{"q":["a"]},"text":""}`,
		"reply to nothing":    `{"kind":"reply","id":"` + id + `","answers":{"q":["a"]}}`,
		"reply of nothing":    `{"kind":"reply","id":"` + id + `","request_id":"q"}`,
	} {
		t.Run(name, func(t *testing.T) {
			lines := all(t, file(t, line+"\n"+steer("next")+"\n"))
			if len(lines) != 2 || lines[1].Err != nil || lines[1].Message.Text != "next" {
				t.Fatalf("%+v", lines)
			}
			if refused := lines[0].Err; refused == nil || refused.Reason != input.Invalid || len(refused.Error()) > 256 {
				t.Fatalf("%+v", refused)
			}
		})
	}
}

func TestTheLimitCountsTheNewline(t *testing.T) {
	const longest = input.MaxLineBytes - 1
	for _, last := range []string{"\n", ""} {
		lines := all(t, file(t, steerOf(longest)+"\n"+steerOf(longest+1)+"\n"+steer("next")+"\n"+steerOf(3*input.MaxLineBytes)+"\n"+steerOf(longest+1)+last))
		if len(lines) != 5 {
			t.Fatalf("%d lines", len(lines))
		}
		for index, long := range []bool{false, true, false, true, true} {
			line := lines[index]
			if line.Number != uint64(index+1) || (line.Err != nil) != long || long && line.Err.Reason != input.TooLong {
				t.Errorf("line %d: %v", index+1, line.Err)
			}
		}
	}
}

func TestABrokenLastLineIsRefused(t *testing.T) {
	lines := all(t, file(t, steer("whole")+"\n"+`{"kind":"steer","id":"`))
	if len(lines) != 2 || lines[0].Err != nil || lines[1].Err == nil || lines[1].Err.Reason != input.Invalid {
		t.Fatalf("%+v", lines)
	}
}

func TestSilenceIsWaitedForOnlyAsLongAsAllowed(t *testing.T) {
	reader, _ := pipe(t)
	started := time.Now()
	line, read, err := reader.Next(t.Context(), 120*time.Millisecond)
	if took := time.Since(started); err != nil || line != nil || read || took < 100*time.Millisecond || took > 5*time.Second {
		t.Fatalf("after %s: %+v %t %v", took, line, read, err)
	}
}

func next(t *testing.T, reader *input.Reader, wait time.Duration) (*input.Line, bool) {
	t.Helper()
	line, read, err := reader.Next(t.Context(), wait)
	must(t, err)
	return line, read
}

func TestALineIsKeptUntilItIsComplete(t *testing.T) {
	reader, writer := pipe(t)
	for _, piece := range []string{steer("a")[:5], steer("a")[5:]} {
		_, err := io.WriteString(writer, piece)
		must(t, err)
		if line, read := next(t, reader, 0); line != nil || !read {
			t.Fatalf("piece: %+v %t", line, read)
		}
	}
	_, err := io.WriteString(writer, "\n"+steer("b")+"\n")
	must(t, err)
	for _, want := range []string{"a", "b"} {
		if line, _ := next(t, reader, 0); line == nil || line.Message.Text != want {
			t.Fatalf("want %s: %+v", want, line)
		}
	}
	if reader.Ended() {
		t.Fatal("an open pipe ended")
	}
	must(t, writer.Close())
	if line, _ := next(t, reader, time.Minute); line != nil || !reader.Ended() {
		t.Fatalf("closed pipe: %+v", line)
	}
}

// A line that does not end must not hold the watch, however much of it is
// already there, and it is refused once.
func TestAnEndlessLineNeverHoldsItsCaller(t *testing.T) {
	path := filepath.Join(t.TempDir(), "input")
	must(t, os.WriteFile(path, nil, 0o600))
	must(t, os.Truncate(path, 64<<20))
	source, err := os.Open(path)
	must(t, err)
	defer func() { must(t, source.Close()) }()
	reader, err := input.NewReader(source)
	must(t, err)
	refused, before := 0, int64(0)
	for range 5 {
		line, _, readErr := reader.Next(t.Context(), time.Minute)
		must(t, readErr)
		at, seekErr := source.Seek(0, io.SeekCurrent)
		must(t, seekErr)
		if took := at - before; took == 0 || took > input.MaxLineBytes+1 {
			t.Fatalf("one call read %d bytes", took)
		}
		before = at
		if line != nil {
			refused++
		}
	}
	if refused != 1 {
		t.Fatalf("%d refusals of one line", refused)
	}
}

func TestALongLineThatWaitsArrivesInOneCall(t *testing.T) {
	line, _, err := file(t, steerOf(500<<10)+"\n").Next(t.Context(), 0)
	if err != nil || line == nil || line.Err != nil {
		t.Fatalf("%+v %v", line, err)
	}
}

func TestOnlyInputThatCanBeReadSafelyIsTaken(t *testing.T) {
	null, err := os.Open(os.DevNull)
	must(t, err)
	defer func() { must(t, null.Close()) }()
	reader, err := input.NewReader(null)
	if err != nil || !reader.Ended() {
		t.Fatalf("null device: %v", err)
	}
	device, err := os.Open("/dev/zero")
	must(t, err)
	defer func() { must(t, device.Close()) }()
	for name, source := range map[string]io.Reader{"device": device, "none": nil, "no file": strings.NewReader("")} {
		var unsupported *input.UnsupportedError
		if _, err = input.NewReader(source); !errors.As(err, &unsupported) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestBrokenInputIsAnErrorAndNotItsEnd(t *testing.T) {
	_, writer := pipe(t)
	reader, err := input.NewReader(writer)
	must(t, err)
	must(t, writer.Close())
	var broken *input.ReadError
	if _, _, err = reader.Next(t.Context(), time.Second); !errors.As(err, &broken) || reader.Ended() {
		t.Fatalf("%v", err)
	}
}

func TestACancelledCallerStopsWaiting(t *testing.T) {
	reader, _ := pipe(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := reader.Next(ctx, time.Minute); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
