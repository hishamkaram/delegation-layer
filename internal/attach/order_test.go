package attach_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/attach"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// told lists what a person reads, in the order it was sent.
func (w watched) told() []string {
	var told []string
	for _, sent := range w.records {
		switch {
		case sent.Question != nil:
			told = append(told, "asked "+sent.Question.Questions[0].Text)
		case sent.Message != nil:
			told = append(told, "sent "+sent.Message.Text)
		case sent.Delivery != nil:
			told = append(told, sent.Delivery.State)
		case sent.Output != nil:
			told = append(told, sent.Output.Text.Text)
		}
	}
	return told
}

func say(text string) string { return `{"say":["` + text + `"]}` + "\n" }

func (l *liveTask) steer(number int, text string) {
	l.t.Helper()
	_, err := l.td.SubmitInteractionContext(l.t.Context(), taskinteraction.InteractionMessage{ID: messageID(number), Kind: "steer", TurnID: "turn", Text: text}, nil)
	l.must(err)
}

// Whoever comes back reads the same story as one who stayed.
func TestMessagesStandWhereTheyWereSentAmongTheOutput(t *testing.T) {
	t.Parallel()
	live := launch(t, true)
	live.write(say("one") + `{"say":["tw`)
	live.ask("color", "Which?")
	live.write(`o"]}` + "\n")
	live.steer(1, "faster")
	live.deliver(1, "unknown")
	live.write(say("three"))
	live.deliver(1, "acknowledged")
	live.finish(0)
	want := []string{"one", "asked Which?", "two", "sent faster", "unknown", "three", "acknowledged"}
	whole := live.watchAll(attach.Options{Native: true})
	if !slices.Equal(whole.told(), want) {
		t.Fatalf("told %q, want %q", whole.told(), want)
	}
	if asked := whole.of(record.TypeQuestion)[0].Question; asked.StdoutBytes == nil || *asked.StdoutBytes != int64(len(say("one")+`{"say":["tw`)) {
		t.Fatalf("the question's place: %v", asked.StdoutBytes)
	}
	for cut := range whole.records {
		first := live.watch(t.Context(), commonCatalog(t), attach.Options{Native: true}, leaveAtRecord(cut+1))
		second := live.watchAll(attach.Options{Native: true, After: first.last().Cursor})
		if told := slices.Concat(first.told(), second.told()); !slices.Equal(told, want) {
			t.Fatalf("left after record %d: told %q", cut+1, told)
		}
	}
}

func TestAWatchThatSkipsEarlierOutputSaysSoBeforeAnythingElse(t *testing.T) {
	t.Parallel()
	live := launch(t, true)
	live.ask("early", "early?")
	for line := range 200 {
		live.write(say(fmt.Sprintf("%0*d", 1000, line)))
	}
	live.ask("late", "late?")
	live.write(say("last"))
	live.finish(0)
	got := live.watchAll(attach.Options{})
	told := got.told()
	if got.records[1].Omitted == nil || told[0] != "asked early?" || !strings.HasSuffix(told[len(told)-3], "199") || told[len(told)-2] != "asked late?" || told[len(told)-1] != "last" {
		t.Fatalf("second record %+v, first %.20q, last %.20q", got.records[1], told[0], told[len(told)-3:])
	}
}

// A runner of an earlier release says nothing about the order, and a place that
// the output never reached says nothing either.
func TestAnUnknownPlaceIsLeftOutAndNothingIsLost(t *testing.T) {
	t.Parallel()
	for name, prepare := range map[string]func(*liveTask){
		"previous version":  func(l *liveTask) { l.journalVersion = 3 },
		"earliest version":  func(l *liveTask) { l.journalVersion = 0 },
		"beyond the output": func(*liveTask) {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			live := admit(t, true)
			prepare(live)
			live.start()
			live.write(say("one"))
			live.ask("color", "Which?")
			if name == "beyond the output" {
				live.changeRecord(2, `"stdout_bytes":`+fmt.Sprint(len(say("one"))), `"stdout_bytes":9999`)
			}
			live.finish(0)
			got := live.watchAll(attach.Options{})
			asked := got.of(record.TypeQuestion)
			if len(asked) != 1 || asked[0].Question.StdoutBytes != nil || !slices.Equal(got.texts(), []string{"one"}) {
				t.Fatalf("told %q, question %+v", got.told(), asked)
			}
			encoded, err := json.Marshal(asked[0])
			if err != nil || strings.Contains(string(encoded), "stdout_bytes") {
				t.Fatalf("%s, %v", encoded, err)
			}
		})
	}
}

func (l *liveTask) changeRecord(sequence int, old, changed string) {
	l.t.Helper()
	path := filepath.Join(l.td.Dir, "interaction", fmt.Sprintf("%020d.json", sequence))
	data, err := os.ReadFile(path)
	l.must(err)
	if strings.Count(string(data), old) != 1 {
		l.t.Fatalf("%q is not once in %s", old, data)
	}
	l.must(os.Remove(path))
	l.must(os.WriteFile(path, []byte(strings.Replace(string(data), old, changed, 1)), 0o600))
}

// slowStore stops between measuring the output for a message and saving it.
type slowStore struct {
	faultfixture.BaseFaultInjector
	measured, resume chan struct{}
}

func (s *slowStore) OnStageBarrier(string) error {
	close(s.measured)
	<-s.resume
	return nil
}

// steerSlowly starts to save a message and returns once it was measured. resume
// saves it.
func (l *liveTask) steerSlowly(number int, text string) (resume func()) {
	l.t.Helper()
	store, err := taskdir.OpenStore(l.store.Root)
	l.must(err)
	td, err := store.OpenTask(l.id)
	l.must(err)
	slow := &slowStore{measured: make(chan struct{}), resume: make(chan struct{})}
	store.SetFaultInjector(slow)
	saved := make(chan error, 1)
	go func() {
		_, submitErr := td.SubmitInteractionContext(l.t.Context(), taskinteraction.InteractionMessage{ID: messageID(number), Kind: "steer", Text: text}, nil)
		saved <- errors.Join(submitErr, td.Close(), store.Close())
	}()
	<-slow.measured
	return func() {
		close(slow.resume)
		if err := <-saved; err != nil {
			l.t.Error(err)
		}
	}
}

// inOwnTime runs a watch whose clock stands still while files are read and
// saved, so that no limit depends on how busy the machine is.
func inOwnTime(t *testing.T, test func(*testing.T)) {
	t.Helper()
	t.Parallel()
	synctest.Test(t, test)
}

// Output must not overtake a message that was sent before it, however slowly
// the message is saved, also after an earlier message was saved slowly.
func TestOutputWaitsForAMessageThatIsBeingSaved(t *testing.T) {
	inOwnTime(t, func(t *testing.T) {
		const slowly = 900 * time.Millisecond
		live := launch(t, true)
		live.write(say("one"))
		live.steer(3, "first")
		time.AfterFunc(slowly, live.steerSlowly(1, "faster"))
		got := live.watch(t.Context(), commonCatalog(t), attach.Options{}, func(sent record.Record) error {
			switch {
			case sent.Message != nil && sent.Message.Text == "faster":
				time.AfterFunc(3*slowly, func() {
					save := live.steerSlowly(2, "slower")
					live.write(say("two"))
					time.AfterFunc(slowly, save)
				})
			case sent.Output != nil && sent.Output.Text.Text == "two":
				live.finish(0)
			}
			return nil
		})
		if want := []string{"one", "sent first", "sent faster", "sent slower", "two"}; got.err != nil || !slices.Equal(got.told(), want) {
			t.Fatalf("told %q, want %q: %v", got.told(), want, got.err)
		}
	})
}

// Messages may be saved one directly after the other, so that nobody ever sees
// the lock free. Each of them is waited for, unless they do not say where they
// belong. Those must not hold the output back.
func TestOutputWaitsForEveryMessageInARow(t *testing.T) {
	for name, test := range map[string]struct {
		journalVersion int
		want           []string
	}{
		"with places":    {4, []string{"one", "sent first", "sent second", "two", "sent third", "three"}},
		"without places": {3, []string{"sent first", "sent second", "one", "two", "three", "sent third"}},
	} {
		t.Run(name, func(t *testing.T) {
			inOwnTime(t, func(t *testing.T) {
				const slowly = 900 * time.Millisecond
				live := admit(t, true)
				live.journalVersion = test.journalVersion
				live.start()
				live.write(say("one"))
				live.steer(4, "first")
				second := live.steerSlowly(1, "second")
				live.write(say("two"))
				time.AfterFunc(slowly, func() {
					second()
					third := live.steerSlowly(2, "third")
					live.write(say("three"))
					time.AfterFunc(slowly, third)
				})
				got := live.watch(t.Context(), commonCatalog(t), attach.Options{}, func(sent record.Record) error {
					if last := test.want[len(test.want)-1]; sent.Output != nil && sent.Output.Text.Text == last || sent.Message != nil && "sent "+sent.Message.Text == last {
						live.finish(0)
					}
					return nil
				})
				if got.err != nil || !slices.Equal(got.told(), test.want) {
					t.Fatalf("told %q, want %q: %v", got.told(), test.want, got.err)
				}
			})
		})
	}
}

// A writer that hangs costs the order of its own message, not the output.
func TestOutputDoesNotWaitForAWriterThatHangs(t *testing.T) {
	inOwnTime(t, func(t *testing.T) {
		live := launch(t, true)
		resume := live.steerSlowly(1, "faster")
		live.write(say("one"))
		got := live.watch(t.Context(), commonCatalog(t), attach.Options{}, func(sent record.Record) error {
			if sent.Output != nil {
				resume()
				live.finish(0)
			}
			return nil
		})
		if want := []string{"one", "sent faster"}; got.err != nil || !slices.Equal(got.told(), want) {
			t.Fatalf("told %q, want %q: %v", got.told(), want, got.err)
		}
	})
}
