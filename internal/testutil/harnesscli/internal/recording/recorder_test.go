package recording

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/hookaction"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/hookconfig"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/settings"
)

func TestEventRecorderWritesImmutableWrapperAndSupervisorReceipts(t *testing.T) {
	dir := t.TempDir()
	recorder := New(settings.HarnessConfig{EventsDirectory: dir, Hooks: hookconfig.HookConfig{Mode: hookconfig.HookNormal}})
	argv := []string{"delegate", "dispatch", "--provider", "fixture:test", "$(literal)"}
	if err := recorder.Begin(argv); err != nil {
		t.Fatal(err)
	}
	commandID := "11111111111111111111111111111111"
	commandArgv := []string{"pueue", "-c", "/private/pueue.yml", "add", "literal;token"}
	recorder.SupervisorEvent(queueprotocol.CommandEvent{CommandID: commandID, Stage: "entry", Argv: commandArgv, ExitCode: -1})
	recorder.SupervisorEvent(queueprotocol.CommandEvent{CommandID: commandID, Stage: "started", Argv: commandArgv, PID: 42, ExitCode: -1})
	recorder.SupervisorEvent(queueprotocol.CommandEvent{CommandID: commandID, Stage: "completed", Argv: commandArgv, PID: 42, ExitCode: 0})
	recorder.executionEvent("start-entry")
	recorder.executionEvent("completion-observed")
	if err := recorder.Finish(0, ""); err != nil {
		t.Fatal(err)
	}
	if err := recorder.Finish(0, ""); !errors.Is(err, errRecorderDuplicate) {
		t.Fatalf("second wrapper completion error=%v", err)
	}

	recorder.mu.Lock()
	wrapperID := recorder.wrapper.receipt.InvocationID
	recorder.mu.Unlock()
	assertWrapperReceipts(t, dir, wrapperID, argv)
	assertSupervisorReceipts(t, dir, commandID, commandArgv)
}

func assertWrapperReceipts(t *testing.T, dir, wrapperID string, argv []string) {
	t.Helper()
	var entry processReceipt
	readCanonical(t, filepath.Join(dir, wrapperID, "entry.json"), &entry)
	if entry.InvocationID != wrapperID || !slices.Equal(entry.Argv, argv) || entry.ExitCode != -1 {
		t.Fatalf("wrapper entry=%+v", entry)
	}
	var completion processReceipt
	readCanonical(t, filepath.Join(dir, wrapperID, "completion.json"), &completion)
	if completion.InvocationID != wrapperID || completion.ExitCode != 0 || completion.Failed {
		t.Fatalf("wrapper completion=%+v", completion)
	}
	var event eventEnvelope
	readCanonical(t, filepath.Join(dir, wrapperID, "event-000001.json"), &event)
	if event.Kind != "execution" || event.Name != "start-entry" || event.Sequence != 1 {
		t.Fatalf("wrapper event=%+v", event)
	}
}

func assertSupervisorReceipts(t *testing.T, dir, commandID string, commandArgv []string) {
	t.Helper()
	var supervisor supervisorCompletion
	readCanonical(t, filepath.Join(dir, commandID, "completion.json"), &supervisor)
	if supervisor.CommandID != commandID || supervisor.PID != 42 || supervisor.ExitCode != 0 || supervisor.Failed {
		t.Fatalf("supervisor completion=%+v", supervisor)
	}
	var supervisorEntry eventEnvelope
	readCanonical(t, filepath.Join(dir, commandID, "entry.json"), &supervisorEntry)
	if supervisorEntry.Kind != "supervisor" || supervisorEntry.Command == nil || !slices.Equal(supervisorEntry.Command.Argv, commandArgv) {
		t.Fatalf("supervisor entry=%+v", supervisorEntry)
	}
}

func TestEventRecorderSerializesConcurrentSupervisorCommands(t *testing.T) {
	dir := t.TempDir()
	recorder := New(settings.HarnessConfig{EventsDirectory: dir, Hooks: hookconfig.HookConfig{Mode: hookconfig.HookNormal}})
	if err := recorder.Begin([]string{"delegate-run", "--root", "/private/root", "task"}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := fmt.Sprintf("%032x", i+1)
			argv := []string{"pueue", "-c", "/private/pueue.yml", "status", "--json"}
			recorder.SupervisorEvent(queueprotocol.CommandEvent{CommandID: id, Stage: "entry", Argv: argv, ExitCode: -1})
			recorder.SupervisorEvent(queueprotocol.CommandEvent{CommandID: id, Stage: "started", Argv: argv, PID: i + 1, ExitCode: -1})
			recorder.SupervisorEvent(queueprotocol.CommandEvent{CommandID: id, Stage: "completed", Argv: argv, PID: i + 1, ExitCode: 0})
		}()
	}
	wg.Wait()
	if err := recorder.Finish(0, ""); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 17 {
		t.Fatalf("event directories=%d want 17", len(entries))
	}
}

func TestPublicationDelayedEventAllowsConcurrentSupervisorCompletion(t *testing.T) {
	dir := t.TempDir()
	cfg := settings.HarnessConfig{EventsDirectory: dir, Hooks: hookconfig.HookConfig{Mode: hookconfig.HookPublicationDelayed}}
	recorder := New(cfg)
	if err := recorder.Begin([]string{"delegate-run", "--root", "/private/root", "task"}); err != nil {
		t.Fatal(err)
	}
	recorder.mu.Lock()
	wrapperID := recorder.wrapper.receipt.InvocationID
	recorder.mu.Unlock()
	publicationEntered := make(chan struct{})
	publicationRelease := make(chan struct{})
	publishedDone := make(chan struct{})
	release := sync.OnceFunc(func() { close(publicationRelease) })
	hooks := hookaction.Bind(cfg.Hooks, recorder.executionEvent, recorder.recordError, func(hookconfig.HookConfig) error {
		close(publicationEntered)
		<-publicationRelease
		return nil
	})
	go func() {
		hooks.Event("published")
		close(publishedDone)
	}()
	t.Cleanup(func() {
		release()
		<-publishedDone
	})
	select {
	case <-publicationEntered:
	case <-publishedDone:
		t.Fatal("publication-delayed hook returned before wait callback entered")
	}

	publishedPath := filepath.Join(dir, wrapperID, "event-000001.json")
	var event eventEnvelope
	readCanonical(t, publishedPath, &event)
	if event.Name != "published" || event.Sequence != 1 {
		t.Fatalf("publication event=%+v", event)
	}
	if !recorder.mu.TryLock() {
		release()
		t.Fatal("publication wait retained the recorder mutex")
	}
	recorder.mu.Unlock()

	commandID := strings.Repeat("1", 32)
	commandArgv := []string{"pueue", "-c", "/private/pueue.yml", "kill", "7"}
	recorder.SupervisorEvent(queueprotocol.CommandEvent{CommandID: commandID, Stage: "entry", Argv: commandArgv, ExitCode: -1})
	recorder.SupervisorEvent(queueprotocol.CommandEvent{CommandID: commandID, Stage: "started", Argv: commandArgv, PID: 42, ExitCode: -1})
	recorder.SupervisorEvent(queueprotocol.CommandEvent{CommandID: commandID, Stage: "completed", Argv: commandArgv, PID: 42, ExitCode: 0})
	assertSupervisorReceipts(t, dir, commandID, commandArgv)
	select {
	case <-publishedDone:
		t.Fatal("publication-delayed event returned before explicit release")
	default:
	}
	release()
	<-publishedDone
	if err := recorder.Finish(0, ""); err != nil {
		t.Fatal(err)
	}
}

func TestPublicationDelayedHookLatchesWaitError(t *testing.T) {
	dir := t.TempDir()
	parent := filepath.Join(dir, "release-parent")
	if err := os.WriteFile(parent, []byte("not a directory\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := settings.HarnessConfig{EventsDirectory: dir, Hooks: hookconfig.HookConfig{Mode: hookconfig.HookPublicationDelayed, ReleasePath: filepath.Join(parent, "publication.release")}}
	recorder := New(cfg)
	if err := recorder.Begin([]string{"delegate-run", "--root", "/private/root", "task"}); err != nil {
		t.Fatal(err)
	}
	recorder.ExecutionHooks(cfg.Hooks).Event("published")
	if err := recorder.Finish(0, ""); err == nil {
		t.Fatal("publication wait error was not latched")
	}
	recorder.mu.Lock()
	wrapperID := recorder.wrapper.receipt.InvocationID
	recorder.mu.Unlock()
	var completion processReceipt
	readCanonical(t, filepath.Join(dir, wrapperID, "completion.json"), &completion)
	if !completion.Failed || completion.Error == "" {
		t.Fatalf("latched publication wait error missing from completion=%+v", completion)
	}
}

func readCanonical(t *testing.T, path string, value any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = controlrecord.DecodeStrict(data, value); err != nil {
		t.Fatal(err)
	}
}
