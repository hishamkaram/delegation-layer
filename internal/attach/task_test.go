package attach_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/attach"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/testsupport/displayfixture"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// sayConverter reads {"say":["one","two"]}: one text output for each entry.
func sayConverter(line providerjson.Value, emit display.Emit) error {
	fields, err := line.Object("say")
	if err != nil {
		return err
	}
	return fields["say"].Array(func(text providerjson.Value) error {
		return display.EmitText(text, "answer", display.Append, emit)
	})
}

func commonCatalog(t testing.TB) provider.Catalog {
	return displayfixture.Catalog(t, func(taskspec.TaskRecord) display.Converter {
		return display.Converter{Revision: "say-1", Convert: sayConverter}
	})
}

// liveTask plays the runner of one task through the production store.
type liveTask struct {
	t              testing.TB
	store          *taskdir.Store
	td             *taskdir.TaskDir
	id             string
	interactive    bool
	journalVersion int
	able           taskinteraction.InteractionCapabilities
	permit         *taskdir.StartPermit
	stdout, stderr io.WriteCloser
}

// admit creates a task that was not launched.
func admit(t testing.TB, interactive bool) *liveTask {
	t.Helper()
	store, source, _ := lifecyclefixture.NewAppTestTask(t, false)
	request, meta, err := source.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	brief, err := source.ReadBrief()
	if err != nil {
		t.Fatal(err)
	}
	request.TaskID = strings.Repeat("f", 32)
	request.RequestedConfig.Interactive = interactive
	meta.TaskID, meta.RequestedConfig = request.TaskID, request.RequestedConfig
	td, err := store.CreateTask(request.TaskID, request, brief, meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return &liveTask{t: t, store: store, td: td, id: request.TaskID, interactive: interactive, journalVersion: taskinteraction.CurrentVersion, able: taskinteraction.InteractionCapabilities{Clarification: true, Steering: true}}
}

// queue records that the supervisor took the task and has not started it.
func (l *liveTask) queue() {
	l.t.Helper()
	_, meta, err := l.td.PreparedRecords()
	l.must(err)
	permit, err := l.td.PrepareSubmission(meta.SupervisorConfig)
	l.must(err)
	submitted, err := permit.Record()
	l.must(err)
	l.must(errors.Join(permit.Consume(), permit.Release()))
	supervisor := submitted.Supervisor
	l.must(l.td.RecordSupervisorReceipt(supervisorreceipt.SupervisorReceipt{
		SchemaVersion: task.SchemaVersion, RootID: submitted.RootID, TaskID: submitted.TaskID, SpecSHA256: submitted.SpecSHA256, MetaSHA256: submitted.MetaSHA256,
		NumericTaskID: 7, Label: submitted.Label, ConfigPath: supervisor.ConfigPath, ConfigDigest: supervisor.ConfigDigest, Endpoint: supervisor.Endpoint,
		ObservedVersion: supervisor.ObservedVersion, ClientExecutable: supervisor.ClientExecutable, ClientSHA256: supervisor.ClientSHA256, ResolvedConfigSHA256: supervisor.ResolvedConfigSHA256,
	}))
}

// launch creates a task whose provider runs and wrote nothing yet.
func launch(t testing.TB, interactive bool) *liveTask {
	t.Helper()
	live := admit(t, interactive)
	live.start()
	return live
}

func (l *liveTask) must(err error) {
	l.t.Helper()
	if err != nil {
		l.t.Fatal(err)
	}
}

func (l *liveTask) start() {
	l.t.Helper()
	var err error
	l.permit, err = l.td.PrepareStart(0)
	l.must(err)
	l.t.Cleanup(l.release)
	l.must(l.permit.Consume())
	l.must(l.td.RecordStarted(0))
	if l.interactive {
		l.must(l.td.BeginInteraction())
		able := l.able
		able.Version = l.journalVersion
		l.record(taskinteraction.InteractionEvent{Kind: "ready", TurnID: "turn", Capabilities: &able})
	}
	l.stdout, err = l.td.OpenRawWriter("stdout")
	l.must(err)
	l.stderr, err = l.td.OpenRawWriter("stderr")
	l.must(err)
}

func (l *liveTask) write(text string) {
	l.t.Helper()
	_, err := io.WriteString(l.stdout, text)
	l.must(err)
}

func (l *liveTask) writeError(text string) {
	l.t.Helper()
	_, err := io.WriteString(l.stderr, text)
	l.must(err)
}

func (l *liveTask) record(event taskinteraction.InteractionEvent) {
	l.t.Helper()
	l.must(l.td.RecordInteraction(event))
}

func (l *liveTask) ask(id, text string) {
	l.t.Helper()
	l.record(taskinteraction.InteractionEvent{Kind: "request", Request: &taskinteraction.InteractionRequest{ID: id, TurnID: "turn", Blocking: true, Questions: []taskinteraction.InteractionQuestion{{ID: "q", Text: text, FreeText: true}}}})
}

func (l *liveTask) closeOutput() {
	l.t.Helper()
	if l.stdout == nil {
		return
	}
	l.must(errors.Join(l.stdout.Close(), l.stderr.Close()))
	l.stdout, l.stderr = nil, nil
}

// seal saves the finished output. The runner still holds the task.
func (l *liveTask) seal(exitCode int) {
	l.t.Helper()
	l.closeOutput()
	if l.interactive {
		l.must(l.td.SealInteraction())
	}
	_, err := l.td.Seal(exitrecord.InvocationStarted, exitCode, "", predicateref.FixturePredicateRef())
	l.must(err)
}

func (l *liveTask) publish() {
	l.t.Helper()
	outcome, cleanup, err := l.td.Finalize(predicateref.FixturePredicateRef())
	if l.must(errors.Join(cleanup, err)); outcome == nil {
		l.t.Fatal("no outcome was published")
	}
}

// release lets go of the task, as the end of the runner process does.
func (l *liveTask) release() {
	l.t.Helper()
	l.closeOutput()
	l.must(l.permit.Release())
}

// collect publishes for a runner that let go too early, as the command does.
func (l *liveTask) collect() {
	l.t.Helper()
	outcome, cleanup, err := l.td.Collect(predicateref.FixturePredicateRef())
	if l.must(errors.Join(cleanup, err)); outcome == nil {
		l.t.Fatal("no outcome was collected")
	}
}

func (l *liveTask) removeRecord(name string) {
	l.t.Helper()
	l.must(os.Remove(filepath.Join(l.td.Dir, name)))
}

// finish ends the task as a runner does.
func (l *liveTask) finish(exitCode int) {
	l.t.Helper()
	l.seal(exitCode)
	l.publish()
	l.release()
}

type watched struct {
	records []record.Record
	exit    int
	after   string
	err     error
}

func (l *liveTask) watch(ctx context.Context, catalog provider.Catalog, options attach.Options, emit attach.Emit) (result watched) {
	l.t.Helper()
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, l.store.Root, predicate.Default())
	if err != nil {
		l.t.Error(err)
		return watched{err: err}
	}
	defer func() {
		if closeErr := reader.Close(); closeErr != nil {
			l.t.Error(closeErr)
		}
	}()
	result.exit, result.after, result.err = attach.Run(ctx, reader, catalog, l.id, options, func(sent record.Record) error {
		if emit != nil {
			if emitErr := emit(sent); emitErr != nil {
				return emitErr
			}
		}
		result.records = append(result.records, sent)
		return nil
	})
	return result
}

// watchAll watches with the common converter and requires an end.
func (l *liveTask) watchAll(options attach.Options) watched {
	l.t.Helper()
	result := l.watch(l.t.Context(), commonCatalog(l.t), options, nil)
	if result.err != nil {
		l.t.Fatal(result.err)
	}
	return result
}

func (w watched) of(kind record.Type) []record.Record {
	var found []record.Record
	for _, sent := range w.records {
		if sent.Type == kind {
			found = append(found, sent)
		}
	}
	return found
}

func (w watched) texts() []string {
	var texts []string
	for _, sent := range w.of(record.TypeOutput) {
		if sent.Output.Text != nil {
			texts = append(texts, sent.Output.Text.Text)
		}
	}
	return texts
}
