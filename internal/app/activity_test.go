package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/connectorfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootjournal"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootrunner"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/wireenvelope"
	"github.com/hishamkaram/delegation-layer/internal/attach"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	"github.com/hishamkaram/delegation-layer/internal/history"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/testsupport/displayfixture"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/indexrecord"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/workingdetail"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

// The status command and the task list are two views of the same task folder.
// Whatever its records say, both must show the same state.
func TestStatusAndTaskListShowTheSameState(t *testing.T) {
	idle := Dependencies{ResourceChecker: resourcecheck.Clear()}
	for name, tc := range map[string]struct {
		prepare func(t *testing.T) (root, id string, deps Dependencies)
		want    activity.State
	}{
		"not submitted": {
			prepare: func(t *testing.T) (string, string, Dependencies) {
				store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
				return store.Root, td.TaskID, idle
			},
			want: activity.State{Name: activity.Unknown, Reason: activity.NotSubmitted},
		},
		"open question": {
			prepare: func(t *testing.T) (string, string, Dependencies) {
				store, td, _ := newAppInteractiveTask(t)
				return store.Root, td.TaskID, idle
			},
			want: activity.State{Name: activity.WaitingForYou},
		},
		"lost runner": {
			prepare: func(t *testing.T) (string, string, Dependencies) {
				store, td, permit := newAppInteractiveTask(t)
				if err := permit.Release(); err != nil {
					t.Fatal(err)
				}
				return store.Root, td.TaskID, idle
			},
			want: activity.State{Name: activity.Unknown, Reason: activity.RunnerGone},
		},
		"sealed": {
			prepare: func(t *testing.T) (string, string, Dependencies) {
				store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
				return store.Root, td.TaskID, idle
			},
			want: activity.State{Name: activity.Finishing},
		},
		"finished": {
			prepare: func(t *testing.T) (string, string, Dependencies) {
				store, td := finishedAppTask(t)
				return store.Root, td.TaskID, idle
			},
			want: activity.State{Name: activity.Ended},
		},
		"finished beside a damaged lifetime record": {
			prepare: func(t *testing.T) (string, string, Dependencies) {
				store, td := finishedAppTask(t)
				if err := os.MkdirAll(filepath.Join(td.Dir, "lifetime"), 0o700); err != nil {
					t.Fatal(err)
				}
				testfile.Write(t, filepath.Join(td.Dir, "lifetime", "worker-wait.json"), []byte("damaged"))
				return store.Root, td.TaskID, idle
			},
			want: activity.State{Name: activity.Ended},
		},
		"damaged seal": {
			prepare: func(t *testing.T) (string, string, Dependencies) {
				store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
				testfile.Write(t, filepath.Join(td.Dir, "provider.exit"), []byte("damaged"))
				return store.Root, td.TaskID, idle
			},
			want: activity.State{Name: activity.Unknown, Reason: activity.RecordsUnreadable},
		},
		"interrupted by a restart": {
			prepare: func(t *testing.T) (string, string, Dependencies) {
				fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedPreviousBoot, LaunchEnvironment: true})
				return fixture.root, fixture.req.TaskID, rebootDependencies(t, fixture)
			},
			want: activity.State{Name: activity.Ended, Reason: activity.Interrupted},
		},
	} {
		t.Run(name, func(t *testing.T) {
			root, id, deps := tc.prepare(t)
			shown := status(Arguments{Values: commandinput.Values{Root: root, TaskID: id}}, deps).response.Activity
			listed := taskListState(t, root, id, nil)
			if shown == nil || listed == nil || *shown != *listed {
				t.Fatalf("status shows %+v, the task list shows %+v", shown, listed)
			}
			got := *shown
			got.LastOutputAt = ""
			if got != tc.want {
				t.Fatalf("state = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// A caller that only collects must see that nobody works on the task.
func TestAPendingCollectSaysWhatTheTaskIsDoing(t *testing.T) {
	store, td, permit := newAppInteractiveTask(t)
	if err := permit.Release(); err != nil {
		t.Fatal(err)
	}
	arguments := Arguments{Values: commandinput.Values{Command: "collect", Root: store.Root, TaskID: td.TaskID}}
	deps := Dependencies{ResourceChecker: resourcecheck.Clear()}
	for caller, result := range map[string]commandResult{
		"command line": runLocalCommand(arguments, deps),
		"with context": runCommandContext(t.Context(), arguments, deps),
	} {
		if doing := result.response.Activity; result.code != 3 || result.err != nil || doing == nil || doing.Reason != activity.RunnerGone {
			t.Errorf("%s: exit %d, %v, activity %+v", caller, result.code, result.err, doing)
		}
	}
}

// The activity is a second look at the root. Another root on the same path can
// have a task with the same ID.
func TestActivityOfAnotherRootIsNotShown(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
	for rootID, same := range map[string]bool{store.RootID: true, strings.Repeat("e", 32): false} {
		var reports []error
		deps := Dependencies{ResourceChecker: resourcecheck.Clear(), ReportDiagnostic: func(err error) { reports = append(reports, err) }}
		records := commandResult{response: controlresponse.Envelope{RootID: rootID, TaskID: td.TaskID}}
		observeRecords(t.Context(), store.Root, deps, &records)
		collected := observeActivity(t.Context(), store.Root, rootID, td.TaskID, deps)
		if (records.response.Activity != nil) != same || (collected != nil) != same || (len(reports) == 0) != same {
			t.Errorf("same root %t: status %+v, collect %+v, reports %v", same, records.response.Activity, collected, reports)
		}
	}
}

// The Gateway gets the answer that it got before.
func TestAPendingGatewayCollectGetsNoActivity(t *testing.T) {
	f := bindConnectorFixture(connectorfixture.Open(t))
	arguments := Arguments{Values: commandinput.Values{Command: "collect", Root: f.Store.Root, TaskID: f.Request.TaskID, Connector: commandinput.ConnectorArguments{ExpectedRoot: f.RootToken, ExpectedProject: f.ProjectToken, ControlTimeout: time.Minute}}, connectorOrigin: &f.Origin}
	if result := runCommandContext(t.Context(), arguments, f.deps); result.code != 3 || result.err != nil || result.response.Activity != nil {
		t.Fatalf("exit %d, %v, activity %+v", result.code, result.err, result.response.Activity)
	}
}

// The task list, status and attach also name the same step. Another device gets
// the answer it got before.
func TestEveryLocalViewShowsTheSameWorkingDetail(t *testing.T) {
	store, td, _ := newReadyInteractiveTask(t)
	catalog := displayfixture.Catalog(t, func(taskspec.TaskRecord) display.Converter {
		return display.Converter{Revision: "step-1", Convert: func(line providerjson.Value, emit display.Emit) error {
			return display.EmitText(line, "step", display.Replace, emit)
		}}
	})
	output, err := td.OpenRawWriter("stdout")
	if err != nil {
		t.Fatal(err)
	}
	_, err = output.Write([]byte("\"Reading\"\n\"Testing the change\"\n\"Not finis"))
	if err = errors.Join(err, output.Close()); err != nil {
		t.Fatal(err)
	}
	want := activity.State{Name: activity.Working, Detail: "Testing the change"}
	deps := Dependencies{ResourceChecker: resourcecheck.Clear(), Catalog: catalog}
	arguments := Arguments{Values: commandinput.Values{Root: store.Root, TaskID: td.TaskID}}
	if shown := status(arguments, deps).response.Activity; shown == nil || *shown != want {
		t.Errorf("status shows %+v", shown)
	}
	if listed := taskListState(t, store.Root, td.TaskID, catalog); listed == nil || *listed != want {
		t.Errorf("the task list shows %+v", listed)
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	enough := errors.New("the first record is enough")
	_, _, err = attach.Run(t.Context(), reader, catalog, td.TaskID, attach.Options{}, func(sent record.Record) error {
		if sent.State == nil || sent.State.Activity != want {
			t.Errorf("attach shows %+v", sent.State)
		}
		return enough
	})
	if !errors.Is(err, enough) {
		t.Error(err)
	}
	pin, err := reader.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	deps.remoteRootPin = &pin
	if remote := status(arguments, deps).response.Activity; remote == nil || *remote != (activity.State{Name: activity.Working}) {
		t.Errorf("another device is told %+v", remote)
	}
}

// A task that starts has done no step yet, but what holds it must be visible.
func TestAStartingTaskShowsOnlyItsNewestWarning(t *testing.T) {
	store, td, _ := newStartingInteractiveTask(t)
	catalog := displayfixture.Catalog(t, func(taskspec.TaskRecord) display.Converter {
		return display.Converter{Revision: "step-1", Convert: func(line providerjson.Value, emit display.Emit) error {
			text, err := line.String(1 << 10)
			if err != nil {
				return err
			}
			if warning, found := strings.CutPrefix(text, "warning: "); found {
				return emit(display.Output{Kind: display.KindNotice, Notice: &display.Notice{Level: display.Warning, Text: warning}})
			}
			return display.EmitText(line, "step", display.Replace, emit)
		}}
	})
	output, err := td.OpenRawWriter("stdout")
	if err != nil {
		t.Fatal(err)
	}
	_, err = output.Write([]byte("\"warning: An extension asked\"\n\"Reading\"\n"))
	if err = errors.Join(err, output.Close()); err != nil {
		t.Fatal(err)
	}
	want := activity.State{Name: activity.Starting, Detail: "An extension asked"}
	deps := Dependencies{ResourceChecker: resourcecheck.Clear(), Catalog: catalog}
	shown := status(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: td.TaskID}}, deps).response.Activity
	if shown == nil || *shown != want {
		t.Errorf("status shows %+v", shown)
	}
	if listed := taskListState(t, store.Root, td.TaskID, catalog); listed == nil || *listed != want {
		t.Errorf("the task list shows %+v", listed)
	}
}

func taskListState(t *testing.T, root, id string, converters workingdetail.Converters) (state *activity.State) {
	t.Helper()
	home := t.TempDir()
	catalog, err := history.Open(t.Context(), history.Options{Root: root, Environment: []string{"HOME=" + home, "XDG_CACHE_HOME=" + filepath.Join(home, "cache")}, Registry: predicate.Default(), Converters: converters})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := catalog.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	results, err := catalog.ObserveBatch(t.Context(), []history.Identity{{Kind: indexrecord.IndexLocal, TaskID: id}})
	if err != nil {
		t.Fatal(err)
	}
	return results[0].Activity
}

func finishedAppTask(t *testing.T) (*taskdir.Store, *taskdir.TaskDir) {
	t.Helper()
	store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
	outcome, cleanup, err := td.Collect(predicateref.FixturePredicateRef())
	if outcome == nil || errors.Join(cleanup, err) != nil {
		t.Fatalf("fixture publication: %v %v", cleanup, err)
	}
	return store, td
}

// The origin keeps only the newest answer of a remote device. Any of them must
// therefore say what the task is doing, not only the answer to status.
func TestEveryRemoteAnswerAboutATaskCarriesItsState(t *testing.T) {
	fixture := remoteInteractiveBoundaryFixture(t)
	question := taskinteraction.InteractionRequest{ID: "question", TurnID: "turn-1", Questions: []taskinteraction.InteractionQuestion{{ID: "color", Text: "Choose", FreeText: true}}}
	if err := fixture.td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "request", Request: &question}); err != nil {
		t.Fatal(err)
	}
	message := &taskinteraction.InteractionMessage{ID: strings.Repeat("b", 32), Kind: "reply", RequestID: "question", Answers: map[string][]string{"color": {"Blue"}}}
	for _, operation := range []remoteprotocol.Operation{remoteprotocol.Status, remoteprotocol.Collect, remoteprotocol.Events, remoteprotocol.Reconcile, remoteprotocol.Reply} {
		request := fixture.request(operation)
		if operation == remoteprotocol.Reply {
			request.Control = &remoteprotocol.Control{ID: message.ID, Message: message}
		}
		doing := wireenvelope.Decode(t, remoteFeature(fixture.deps).Execute(t.Context(), request)).Activity
		if doing == nil || doing.Name != activity.WaitingForYou {
			t.Errorf("%s: state = %+v; want %s", operation, doing, activity.WaitingForYou)
		}
	}
}

// A replaced root is only read, never controlled, and still says the state.
func TestRemoteAnswerFromAReplacedRootCarriesTheState(t *testing.T) {
	fixture := newRemoteServerFixture(t, true)
	request := fixture.request(remoteprotocol.Status)
	changed := *request.Expected
	changed.RootInode++
	request.Expected = &changed
	for _, operation := range []remoteprotocol.Operation{remoteprotocol.Status, remoteprotocol.Collect} {
		request.Operation = operation
		response := remoteFeature(fixture.deps).Execute(t.Context(), request)
		if doing := wireenvelope.Decode(t, response).Activity; !response.RootPinChanged || doing == nil || doing.Name != activity.Ended {
			t.Errorf("%s: state = %+v, root replaced %v; want %s", operation, doing, response.RootPinChanged, activity.Ended)
		}
	}
}
