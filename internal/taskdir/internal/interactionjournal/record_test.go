package interactionjournal_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/interactionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func TestNoninteractiveControlReportsUnavailableWithoutCreatingInteraction(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	req, meta, brief := taskfixture.Input(t, store.RootID)
	td, err := store.CreateTask(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, td.Close()) })
	permit := executionfixture.Consume(t, td.PrepareStart)
	t.Cleanup(func() { testassert.Must(t, permit.Release()) })
	testassert.Must(t, td.RecordStarted(0))
	_, err = td.SubmitInteractionContext(t.Context(), taskinteraction.InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", Text: "guidance"}, nil)
	if !errors.Is(err, taskinteraction.ErrInteractionUnavailable) {
		t.Fatalf("noninteractive control hid its unsupported contract: %v", err)
	}
	for _, name := range []string{".interaction.lock", "interaction"} {
		if _, err := os.Lstat(filepath.Join(td.Dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unsupported control created %s: %v", name, err)
		}
	}
}

func TestMissingInteractionLockPreservesInteractiveRequestFaults(t *testing.T) {
	for _, corrupt := range []bool{false, true} {
		t.Run(fmt.Sprintf("corrupt=%t", corrupt), func(t *testing.T) {
			store := storefixture.Open(t, taskdir.InitStore)
			req, meta, brief := taskfixture.Input(t, store.RootID)
			req.RequestedConfig.Interactive = true
			meta.RequestedConfig = req.RequestedConfig
			td, err := store.CreateTask(req.TaskID, req, brief, meta)
			testassert.Must(t, err)
			t.Cleanup(func() { testassert.Must(t, td.Close()) })
			if corrupt {
				testassert.Must(t, os.WriteFile(filepath.Join(td.Dir, "meta.json"), []byte("{"), 0o600))
			}
			_, err = td.SubmitInteractionContext(t.Context(), taskinteraction.InteractionMessage{ID: strings.Repeat("b", 32), Kind: "steer", Text: "guidance"}, nil)
			if err == nil || errors.Is(err, taskinteraction.ErrInteractionUnavailable) {
				t.Fatalf("interactive request fault was hidden as unsupported: %v", err)
			}
			if corrupt {
				var syntax *json.SyntaxError
				if !errors.As(err, &syntax) {
					t.Fatalf("corrupt interactive metadata lost its parse cause: %v", err)
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("uninitialized interactive lock lost its absence: %v", err)
			}
		})
	}
}

func TestInteractionIdentityAndSequenceAreValidated(t *testing.T) {
	_, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	path := filepath.Join(td.Dir, "interaction", "00000000000000000002.json")
	data := []byte(`{"schema_version":1,"root_id":"wrong","task_id":"wrong","event":{"sequence":2,"kind":"closed"}}`)
	testassert.Must(t, os.WriteFile(path, data, 0o600))
	if _, err := td.InteractionState(); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("foreign event accepted: %v", err)
	}
}

func TestInteractionSealClosesInboxAndPreservesReplayReceipt(t *testing.T) {
	_, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	message := taskinteraction.InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", Text: "Focus"}
	_, err := td.SubmitInteraction(message)
	testassert.Must(t, err)
	testassert.Must(t, td.SealInteraction())
	receipt, err := td.SubmitInteraction(message)
	testassert.Must(t, err)
	if receipt.State != "rejected" {
		t.Fatalf("queued message survived closure: %+v", receipt)
	}
	message.ID = strings.Repeat("b", 32)
	if _, err = td.SubmitInteraction(message); !errors.Is(err, taskinteraction.ErrInteractionClosed) {
		t.Fatalf("closed inbox accepted message: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(td.Dir, "raw", "interaction"))
	testassert.Must(t, err)
	if !strings.Contains(string(data), `"kind":"closed"`) {
		t.Fatal("sealed transcript missing closure")
	}
}

func TestInteractionObserverCannotCloseJournal(t *testing.T) {
	store, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	observer, err := store.OpenTask(td.TaskID)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, observer.Close()) })
	if err = observer.SealInteraction(); !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatalf("observer sealed journal: %v", err)
	}
	state, err := td.InteractionState()
	testassert.Must(t, err)
	if state.Closed {
		t.Fatal("failed observer seal closed the journal")
	}
}

func TestInteractionQueuedTaskRemainsPending(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	req, meta, brief := taskfixture.Input(t, store.RootID)
	req.RequestedConfig.Interactive = true
	meta.RequestedConfig = req.RequestedConfig
	td, err := store.CreateTask(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, td.Close()) })
	state, err := td.InteractionState()
	testassert.Must(t, err)
	if state.Closed || state.TurnID != "" {
		t.Fatalf("queued task falsely closed: %+v", state)
	}
}

func TestInteractionRunnerLossBeforeStartedReceiptClosesObservation(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	req, meta, brief := taskfixture.Input(t, store.RootID)
	req.RequestedConfig.Interactive = true
	meta.RequestedConfig = req.RequestedConfig
	td, err := store.CreateTask(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, td.Close()) })
	permit := executionfixture.Consume(t, td.PrepareStart)
	t.Cleanup(func() { testassert.Must(t, permit.Release()) })
	observer, err := store.OpenTask(td.TaskID)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, observer.Close()) })
	state, err := observer.InteractionState()
	testassert.Must(t, err)
	if state.Closed {
		t.Fatal("live runner falsely closed before recording start")
	}
	testassert.Must(t, permit.Release())
	state, err = observer.InteractionState()
	testassert.Must(t, err)
	if !state.Closed {
		t.Fatal("lost runner left interaction open before recording start")
	}
	if _, err = os.Stat(filepath.Join(td.Dir, "interaction")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("observation created an interaction journal: %v", err)
	}
}
