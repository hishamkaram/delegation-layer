package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/successorview"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/sessionclaim"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/retirementtest"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/storefixture"
)

const (
	continuedProvider     = "fixture:test"
	continuedConversation = "continued-conversation"
)

// continuedStore holds one conversation. The observed task resumed it from an
// earlier task, so its own request names the conversation.
type continuedStore struct {
	*taskdir.Store
	t        *testing.T
	observed *taskdir.TaskDir
	claimed  int
}

func newContinuedStore(t *testing.T) *continuedStore {
	t.Helper()
	s := &continuedStore{Store: storefixture.NewStore(t), t: t}
	s.observed = s.create("a", "0", continuedConversation)
	s.claim("a")
	return s
}

func continuedID(letter string) string { return strings.Repeat(letter, 32) }

func (s *continuedStore) create(letter, predecessor, conversation string) *taskdir.TaskDir {
	s.t.Helper()
	prior := &taskspec.PriorSession{Provider: continuedProvider, ConversationID: conversation, PredecessorTaskID: continuedID(predecessor)}
	td, _ := lifecyclefixture.NewAppTaskInStore(s.t, s.Store, continuedID(letter), false, prior)
	return td
}

func (s *continuedStore) claimsFolder() string {
	return filepath.Join(s.Root, "sessions", taskdigest.ComputeSHA256([]byte(continuedProvider+":"+continuedConversation)))
}

// claim stores the claims in call order, as separate finished turns left them.
func (s *continuedStore) claim(letters ...string) {
	s.t.Helper()
	if err := os.MkdirAll(s.claimsFolder(), 0o700); err != nil {
		s.t.Fatal(err)
	}
	for _, letter := range letters {
		s.claimed++
		data, err := json.Marshal(&sessionclaim.SessionClaimRecord{
			SchemaVersion: task.SchemaVersion, RootID: s.RootID, TaskID: continuedID(letter), Provider: continuedProvider,
			ConversationID: continuedConversation, ClaimedAt: "2026-01-01T00:00:0" + string(rune('0'+s.claimed)) + "Z",
		})
		if err != nil {
			s.t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(s.claimsFolder(), continuedID(letter)+".claim.json"), data, 0o600); err != nil {
			s.t.Fatal(err)
		}
	}
}

func (s *continuedStore) damage(letter string) {
	s.t.Helper()
	if err := os.WriteFile(filepath.Join(s.Root, "tasks", continuedID(letter), "task.json"), []byte("{"), 0o600); err != nil {
		s.t.Fatal(err)
	}
}

type continuedObservation struct {
	command commandResult
	reports []string
}

// observe runs both public commands with only the observed task's ID.
func (s *continuedStore) observe() map[string]continuedObservation {
	s.t.Helper()
	arguments := Arguments{Values: commandinput.Values{Root: s.Root, TaskID: s.observed.TaskID}}
	observations := make(map[string]continuedObservation)
	for name, run := range map[string]func(Dependencies) commandResult{
		"status":  func(d Dependencies) commandResult { return status(arguments, d) },
		"collect": func(d Dependencies) commandResult { return collect(arguments, d.storeDependencies()) },
	} {
		var observation continuedObservation
		observation.command = run(Dependencies{Environment: os.Environ(), ReportDiagnostic: func(err error) {
			if strings.Contains(err.Error(), "continuing task lookup") {
				observation.reports = append(observation.reports, err.Error())
			}
		}})
		observations[name] = observation
	}
	return observations
}

func taskFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := make(map[string]string)
	if err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		files[path] = string(data)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return files
}

func TestStatusAndCollectNameTheContinuingTasks(t *testing.T) {
	s := newContinuedStore(t)
	before := s.observe()
	for name, observation := range before {
		if observation.command.response.ContinuedBy != nil {
			t.Fatalf("%s names a continuation before one exists: %+v", name, observation.command.response.ContinuedBy)
		}
	}
	s.create("b", "a", continuedConversation) // First continuation.
	s.create("c", "b", continuedConversation) // Continues the first one.
	s.create("d", "a", continuedConversation) // Second continuation.
	s.create("e", "a", continuedConversation) // Its request is damaged below.
	s.damage("e")
	gone, _ := lifecyclefixture.NewAppTaskInStore(t, s.Store, continuedID("f"), false, nil)
	retirementtest.Retire(t, s.Store, gone)
	// The predecessor was pruned too, and saved links place it earlier.
	predecessor, _ := lifecyclefixture.NewAppTaskInStore(t, s.Store, continuedID("0"), false, nil)
	retirementtest.Retire(t, s.Store, predecessor)
	s.claim("0", "b", "c", "d", "e", "f")
	// Reading a task of another conversation would report its damaged request.
	for _, letter := range []string{"7", "8", "9"} {
		s.create(letter, "a", "another-conversation")
		s.damage(letter)
	}
	files := taskFiles(t, s.observed.Dir)
	want := &successorview.Response{
		TaskIDs:    []string{continuedID("b"), continuedID("d")},
		Unverified: []successorview.Unverified{{TaskID: continuedID("e"), Reason: "unreadable"}, {TaskID: continuedID("f"), Reason: "pruned"}},
	}
	for name, observation := range s.observe() {
		if got := observation.command.response.ContinuedBy; !reflect.DeepEqual(got, want) {
			t.Errorf("%s continued_by = %+v, want %+v", name, got, want)
		}
		if observation.command.code != before[name].command.code {
			t.Errorf("%s exit code changed from %d to %d", name, before[name].command.code, observation.command.code)
		}
		if len(observation.reports) != 1 || !strings.Contains(observation.reports[0], continuedID("e")) {
			t.Errorf("%s reported %q, want only the damaged claimant", name, observation.reports)
		}
	}
	if !reflect.DeepEqual(taskFiles(t, s.observed.Dir), files) {
		t.Error("the lookup changed the observed task's files")
	}
}

func TestContinuingTaskLookupFailureKeepsTheResult(t *testing.T) {
	for _, tc := range []struct {
		code string
		harm func(*continuedStore) error
	}{
		{"session_claims_unreadable", func(s *continuedStore) error {
			return errors.Join(os.RemoveAll(s.claimsFolder()), os.WriteFile(s.claimsFolder(), nil, 0o600))
		}},
		{"conversation_unreadable", func(s *continuedStore) error {
			return os.WriteFile(filepath.Join(s.observed.Dir, "provider.ref.json"), []byte("{"), 0o600)
		}},
	} {
		t.Run(tc.code, func(t *testing.T) {
			s := newContinuedStore(t)
			before := s.observe()
			if err := tc.harm(s); err != nil {
				t.Fatal(err)
			}
			for name, observation := range s.observe() {
				requireFailedLookup(t, name, tc.code, observation, before[name].command)
			}
		})
	}
}

func requireFailedLookup(t *testing.T, name, code string, observation continuedObservation, want commandResult) {
	t.Helper()
	var output bytes.Buffer
	if err := responsejson.Write(&output, observation.command.response); err != nil {
		t.Fatal(err)
	}
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(output.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if got := string(decoded["continued_by"]); got != `{"task_ids":[],"error":"`+code+`"}` {
		t.Errorf("%s continued_by = %s", name, got)
	}
	if len(observation.reports) != 1 {
		t.Errorf("%s reported %q, want the one cause", name, observation.reports)
	}
	if got := observation.command; got.code != want.code || !errors.Is(got.err, want.err) || got.response.Status != want.response.Status {
		t.Errorf("%s = %+v, want the result without the lookup %+v", name, got, want)
	}
}

func TestRemoteRepliesOmitTheContinuingTasks(t *testing.T) {
	s := newContinuedStore(t)
	s.create("b", "a", continuedConversation)
	s.claim("b")
	pin, err := s.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	adapter := remoteLocalAdapter{deps: Dependencies{Environment: os.Environ()}}
	for _, operation := range []remoteprotocol.Operation{remoteprotocol.Status, remoteprotocol.Collect} {
		response := adapter.Observe(t.Context(), pin, remoteprotocol.Request{Operation: operation, Root: s.Root, TaskID: s.observed.TaskID}, remoteprotocol.Response{}, false)
		var reply map[string]json.RawMessage
		if err := json.Unmarshal(response.Envelope, &reply); err != nil {
			t.Fatal(err)
		}
		if string(reply["task_id"]) != `"`+s.observed.TaskID+`"` || reply["continued_by"] != nil {
			t.Errorf("%s reply = %s", operation, response.Envelope)
		}
	}
	for name, observation := range s.observe() {
		if observation.command.response.ContinuedBy == nil {
			t.Errorf("local %s lost the continuing task", name)
		}
	}
}

func TestContinuingTaskLookupKeepsTheCallersInterruption(t *testing.T) {
	s := newContinuedStore(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	result := commandResult{}
	observeContinuedBy(ctx, s.Store, s.observed, nil, nil, &result)
	if !errors.Is(result.err, context.Canceled) || result.code != 1 || result.response.ContinuedBy != nil {
		t.Fatalf("interrupted lookup = %+v", result)
	}
}
