package interactionjournal_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/interactionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/interactionjournal"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/lifetimefixture"
)

func createInteractive(t *testing.T) *taskdir.TaskDir {
	t.Helper()
	store := storefixture.Open(t, taskdir.InitStore)
	req, meta, brief := taskfixture.Input(t, store.RootID)
	req.RequestedConfig.Interactive = true
	meta.RequestedConfig = req.RequestedConfig
	td, err := store.CreateTask(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, td.Close()) })
	return td
}

func steer(id, text string) taskinteraction.InteractionMessage {
	return taskinteraction.InteractionMessage{ID: strings.Repeat(id, 32), Kind: "steer", Text: text}
}

// The runner makes the journal after its launch mark and before it records the
// start, so a message can arrive at any point of a healthy startup.
func TestAMessageBeforeTheJournalIsToldWhereTheTaskIs(t *testing.T) {
	launching := func(t *testing.T, td *taskdir.TaskDir) *taskdir.StartPermit {
		permit := executionfixture.Consume(t, td.PrepareStart)
		t.Cleanup(func() { testassert.Must(t, permit.Release()) })
		return permit
	}
	for name, test := range map[string]struct {
		reach  func(*testing.T, *taskdir.TaskDir)
		reason taskinteraction.UnavailableReason
	}{
		"queued":         {func(*testing.T, *taskdir.TaskDir) {}, taskinteraction.NotStarted},
		"launching":      {func(t *testing.T, td *taskdir.TaskDir) { launching(t, td) }, taskinteraction.NotReady},
		"new journal":    {func(t *testing.T, td *taskdir.TaskDir) { launching(t, td); testassert.Must(t, td.BeginInteraction()) }, taskinteraction.NotReady},
		"runner is lost": {func(t *testing.T, td *taskdir.TaskDir) { testassert.Must(t, launching(t, td).Release()) }, ""},
		"ended before its launch": {func(t *testing.T, td *taskdir.TaskDir) {
			lifetimefixture.RecordRecoverableLifetime(t, td, "boot")
			lifetimefixture.CloseRunnerLifetimeAs(t, td, lifetimerecord.LifetimeTerminationBudget)
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			td := createInteractive(t)
			test.reach(t, td)
			_, err := td.SubmitInteractionContext(t.Context(), steer("b", "guidance"), nil)
			var unavailable *taskinteraction.UnavailableError
			switch {
			case test.reason == "":
				if !errors.Is(err, taskinteraction.ErrInteractionClosed) {
					t.Fatalf("an ended task answered %v", err)
				}
			case !errors.As(err, &unavailable) || unavailable.Reason != test.reason:
				t.Fatalf("got %v, want %s", err, test.reason)
			}
		})
	}
}

func TestOnlyAMessageThatIsTooLargeItselfIsToldSo(t *testing.T) {
	_, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	for name, size := range map[string]int{"journal limit": 512 << 10, "control record limit": 2 << 20} {
		_, err := td.SubmitInteractionContext(t.Context(), steer("b", strings.Repeat("x", size)), nil)
		var tooLarge *taskinteraction.TooLargeError
		if !errors.As(err, &tooLarge) || tooLarge.Limit != 512<<10 {
			t.Fatalf("%s: %v", name, err)
		}
	}
	entries, err := filepath.Glob(filepath.Join(td.Dir, "interaction", "*"))
	testassert.Must(t, err)
	if len(entries) != 1 {
		t.Fatalf("a refused message changed the journal: %v", entries)
	}
	// Small messages do not fit either once a large question fills the state.
	testassert.Must(t, td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "request", Request: &taskinteraction.InteractionRequest{
		ID: "large", TurnID: "turn-1", Questions: []taskinteraction.InteractionQuestion{{ID: "q", Text: strings.Repeat("x", 253<<10), FreeText: true}},
	}}))
	for index := 0; err == nil && index < 50; index++ {
		message := steer("b", "guidance")
		message.ID = fmt.Sprintf("%032x", index)
		_, err = td.SubmitInteractionContext(t.Context(), message, nil)
	}
	if !errors.Is(err, controlrecord.ErrControlRecordTooBig) || errors.Is(err, taskinteraction.ErrInteractionRequest) {
		t.Fatalf("a full state answered %v", err)
	}
}

// A saved event that no writer could have saved is damage of the journal. It is
// never the refusal of the message or the read that finds it.
func TestASavedEventThatDoesNotFollowIsDamage(t *testing.T) {
	_, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	directory := filepath.Join(td.Dir, "interaction")
	first, err := os.ReadFile(filepath.Join(directory, interactionjournal.Name(1)))
	testassert.Must(t, err)
	again := bytes.Replace(first, []byte(`"sequence":1`), []byte(`"sequence":2`), 1)
	testassert.Must(t, os.WriteFile(filepath.Join(directory, interactionjournal.Name(2)), again, 0o600))
	_, submitErr := td.SubmitInteractionContext(t.Context(), steer("b", "guidance"), nil)
	_, _, readErr := td.InteractionEvents(0)
	for _, err := range []error{submitErr, readErr} {
		if !errors.Is(err, task.ErrEvidenceFault) || !errors.Is(err, taskinteraction.ErrInteractionConflict) {
			t.Fatalf("a repeated event answered %v", err)
		}
	}
}
