package attach_test

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/attach"
	"github.com/hishamkaram/delegation-layer/internal/attach/cursor"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/testsupport/displayfixture"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

var errReaderLeft = errors.New("the reader left")

// bySource keeps what each source promised: every record once and in order.
type bySource struct {
	journal, texts         []string
	stdout, stderr, result strings.Builder
	ends                   int
}

func (b *bySource) add(t *testing.T, sent record.Record) {
	t.Helper()
	switch sent.Type {
	case record.TypeQuestion:
		b.journal = append(b.journal, "question "+sent.Question.ID)
	case record.TypeMessage:
		b.journal = append(b.journal, "message "+sent.Message.Text)
	case record.TypeDelivery:
		b.journal = append(b.journal, "delivery "+sent.Delivery.State)
	case record.TypeOutput:
		b.texts = append(b.texts, sent.Output.Text.Text)
	case record.TypeNative:
		b.piece(t, map[string]*strings.Builder{"stdout": &b.stdout, "stderr": &b.stderr}[sent.Native.Stream], sent.Native.Offset, sent.Native.Data)
	case record.TypeResult:
		b.piece(t, &b.result, sent.Result.Offset, sent.Result.Data)
	case record.TypeEnd:
		b.ends++
	case record.TypeState:
	case record.TypeOmitted, record.TypeError, record.TypeSubmission:
		t.Fatalf("unexpected record %+v", sent)
	}
}

func (b *bySource) piece(t *testing.T, target *strings.Builder, offset int64, data []byte) {
	t.Helper()
	if offset != int64(target.Len()) || len(data) == 0 || len(data) > 64<<10 {
		t.Fatalf("piece of %d bytes at %d after %d bytes", len(data), offset, target.Len())
	}
	target.Write(data)
}

func TestAWatchThatStopsAfterAnyRecordContinuesWithTheNext(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("é", 50_000)
	stdout := `{"say":["one","two","three"]}` + "\n" + `{"say":[]}` + "\n" + `{"say":["` + long + `","after"]}` + "\n" + `{"say":["no newline"]}`
	stderr := "warning\n" + strings.Repeat("e", 70_000) + "\nlast"

	live := launch(t, true)
	live.write(stdout)
	live.writeError(stderr)
	live.ask("same", "first?")
	live.record(taskinteraction.InteractionEvent{Kind: "resolved", RequestID: "same", TurnID: "turn"})
	live.ask("same", "second?")
	live.finish(0)

	catalog := commonCatalog(t)
	options := attach.Options{All: true, Native: true}
	total := len(live.watchAll(options).records)
	if total < 15 {
		t.Fatalf("only %d records: the test no longer cuts inside a line and a result", total)
	}
	for cut := range total {
		var seen bySource
		first := live.watch(t.Context(), catalog, options, leaveAfter(cut+1, &seen, t))
		if cut+1 < total && !errors.Is(first.err, errReaderLeft) {
			t.Fatalf("cut %d: %v", cut, first.err)
		}
		after := first.records[len(first.records)-1].Cursor
		second := live.watch(t.Context(), catalog, attach.Options{Native: true, After: after}, nil)
		if second.err != nil || second.exit != 0 {
			t.Fatalf("cut %d: exit %d, %v", cut, second.exit, second.err)
		}
		for _, sent := range second.records {
			seen.add(t, sent)
		}
		seen.require(t, cut, stdout, stderr, []string{"one", "two", "three", long[:64<<10], long[64<<10:], "after", "no newline"})
	}
}

// leaveAfter accepts count records and then behaves like a reader that left.
func leaveAfter(count int, seen *bySource, t *testing.T) attach.Emit {
	return func(sent record.Record) error {
		if count == 0 {
			return errReaderLeft
		}
		count--
		seen.add(t, sent)
		return nil
	}
}

func (b *bySource) require(t *testing.T, cut int, stdout, stderr string, texts []string) {
	t.Helper()
	if !slices.Equal(b.journal, []string{"question same", "question same"}) {
		t.Fatalf("cut %d: journal %v", cut, b.journal)
	}
	if !slices.Equal(b.texts, texts) {
		t.Fatalf("cut %d: %d texts, want %d", cut, len(b.texts), len(texts))
	}
	if b.stdout.String() != stdout || b.stderr.String() != stderr || b.result.String() != stdout {
		t.Fatalf("cut %d: %d stdout, %d stderr and %d result bytes", cut, b.stdout.Len(), b.stderr.Len(), b.result.Len())
	}
	if b.ends != 1 {
		t.Fatalf("cut %d: %d end records", cut, b.ends)
	}
}

// Output that grows between two watches must be neither skipped nor repeated,
// also when the first watch left before it could report what it skipped.
func TestSkippedOutputIsReportedOnceAndNeverGrows(t *testing.T) {
	t.Parallel()
	line := `{"say":["` + strings.Repeat("x", 1000) + `"]}` + "\n"
	const lines = 100
	for name, taken := range map[string]int{"before the skipped bytes were reported": 1, "after": 2} {
		t.Run(name, func(t *testing.T) {
			live := launch(t, false)
			live.write(strings.Repeat(line, lines))
			first := live.watch(t.Context(), commonCatalog(t), attach.Options{}, leaveAtRecord(taken))
			if !errors.Is(first.err, errReaderLeft) {
				t.Fatal(first.err)
			}
			live.write(strings.Repeat(line, lines))
			live.finish(0)
			second := live.watchAll(attach.Options{After: first.records[len(first.records)-1].Cursor})

			omitted := slices.Concat(first.of(record.TypeOmitted), second.of(record.TypeOmitted))
			if len(omitted) != 1 {
				t.Fatalf("%d omitted records", len(omitted))
			}
			skipped := omitted[0].Omitted.StdoutBytes
			shown := int64(len(first.texts())+len(second.texts())) * int64(len(line))
			if skipped%int64(len(line)) != 0 || skipped+shown != 2*lines*int64(len(line)) {
				t.Fatalf("%d bytes skipped and %d shown of %d", skipped, shown, 2*lines*len(line))
			}
			if kept := lines*int64(len(line)) - skipped; kept < 64<<10 || kept >= 64<<10+int64(len(line)) {
				t.Fatalf("a new watch kept %d earlier bytes", kept)
			}
		})
	}
}

// Both forms of stdout are chosen from one look at a file that keeps growing.
func TestBothFormsOfAGrowingOutputStartAtTheSameLine(t *testing.T) {
	t.Parallel()
	live := launch(t, false)
	live.write(numbered(0, 100))
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		pace := time.NewTicker(50 * time.Microsecond)
		defer pace.Stop()
		for next := 100; ; next++ {
			select {
			case <-stop:
				return
			case <-pace.C:
				if _, err := io.WriteString(live.stdout, numbered(next, next+1)); err != nil {
					t.Error(err)
					return
				}
			}
		}
	}()
	defer func() { close(stop); <-stopped }()
	for range 20 {
		got := live.watch(t.Context(), commonCatalog(t), attach.Options{Native: true}, leaveAfterNative())
		omitted, output, native := got.of(record.TypeOmitted), got.of(record.TypeOutput), got.of(record.TypeNative)
		if len(omitted) != 1 || len(output) == 0 || len(native) == 0 {
			t.Fatalf("%d omitted, %d output, %d native: %v", len(omitted), len(output), len(native), got.err)
		}
		skipped := omitted[0].Omitted.StdoutBytes
		if first := output[0].Output.Text.Text; native[0].Native.Offset != skipped || first != fmt.Sprintf("%0*d", numberBytes, skipped/lineBytes) {
			t.Fatalf("%d bytes skipped, native starts at %d, output at line %s", skipped, native[0].Native.Offset, strings.TrimLeft(first, "0"))
		}
	}
}

const (
	lineBytes   = 1 << 10
	numberBytes = lineBytes - len(`{"say":[""]}`+"\n")
)

// numbered writes lines of lineBytes that say their own number.
func numbered(from, to int) string {
	var lines strings.Builder
	for line := from; line < to; line++ {
		fmt.Fprintf(&lines, "{\"say\":[\"%0*d\"]}\n", numberBytes, line)
	}
	return lines.String()
}

func leaveAfterNative() attach.Emit {
	seen := false
	return func(sent record.Record) error {
		if seen {
			return errReaderLeft
		}
		seen = sent.Type == record.TypeNative
		return nil
	}
}

func leaveAtRecord(taken int) attach.Emit {
	return func(record.Record) error {
		if taken == 0 {
			return errReaderLeft
		}
		taken--
		return nil
	}
}

func TestAWatchThatEndedIsNotRepeated(t *testing.T) {
	t.Parallel()
	for exitCode, want := range map[int]int{0: 0, 1: attach.ExitRejected} {
		live := launch(t, false)
		live.write("answer\n")
		live.finish(exitCode)
		first := live.watchAll(attach.Options{})
		second := live.watchAll(attach.Options{After: first.records[len(first.records)-1].Cursor})
		if first.exit != want || second.exit != want || len(second.records) != 0 {
			t.Fatalf("exit %d, then %d with %d records; want %d and none", first.exit, second.exit, len(second.records), want)
		}
	}
}

// endedWith changes a cursor to one of a watch that ended with exit.
func endedWith(t *testing.T, after string, exit int) string {
	t.Helper()
	data, err := base64.RawURLEncoding.DecodeString(after)
	if err != nil {
		t.Fatal(err)
	}
	var changed cursor.Cursor
	if err = json.Unmarshal(data, &changed); err != nil {
		t.Fatal(err)
	}
	changed.Ended = &exit
	text, err := changed.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return text
}

func TestACursorServesOnlyItsOwnWatch(t *testing.T) {
	t.Parallel()
	live := launch(t, false)
	live.write(`{"say":["one"]}` + "\n")
	live.finish(0)
	after := live.watchAll(attach.Options{}).records[0].Cursor
	changed := displayfixture.Catalog(t, func(taskspec.TaskRecord) display.Converter {
		return display.Converter{Revision: "say-2", Convert: sayConverter}
	})
	other := launch(t, false)
	for name, got := range map[string]watched{
		"an exit that no watch has": live.watch(t.Context(), commonCatalog(t), attach.Options{After: endedWith(t, after, 7)}, nil),
		"another task":              other.watch(t.Context(), commonCatalog(t), attach.Options{After: after}, nil),
		"another native choice":     live.watch(t.Context(), commonCatalog(t), attach.Options{After: after, Native: true}, nil),
		"another converter":         live.watch(t.Context(), changed, attach.Options{After: after}, nil),
		"not a cursor":              live.watch(t.Context(), commonCatalog(t), attach.Options{After: "abc"}, nil),
		"without the converter ":    live.watch(t.Context(), displayfixture.Catalog(t, nil), attach.Options{After: after}, nil),
	} {
		if !errors.Is(got.err, cursor.ErrInvalid) || got.exit != 2 || len(got.records) != 0 {
			t.Errorf("%s: exit %d, %d records, %v", name, got.exit, len(got.records), got.err)
		}
	}
}
