package restartcommand_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/restartcommand"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// answeringOwner answers each restart with the same error. The reply of a real
// owner cannot carry the name of an entry either.
type answeringOwner struct {
	configuration.OwnerRouting
	answer error
}

func (o answeringOwner) RestartOwn(context.Context, *taskdir.Store, infralaunch.LaunchContext, infrarestart.RuntimeRestartReference) (infradisposition.Disposition, infrarestart.RuntimeRestartReport, error) {
	return infradisposition.Disposition{}, infrarestart.RuntimeRestartReport{}, o.answer
}

type restartReply struct {
	code    int
	control *controlresponse.SupervisorControl
	message string
}

// restartRoot is an existing state root and a token for its supervisor.
func restartRoot(t *testing.T) (root, token string) {
	t.Helper()
	root = filepath.Join(t.TempDir(), "state")
	store, err := taskdir.InitStore(root)
	if err != nil {
		t.Fatal(err)
	}
	token, err = infrarestart.FormatRuntimeRestartReference(infrarestart.RuntimeRestartReference{RootID: store.RootID, Startup: infrastartup.StartupReference{
		Sequence: 1, Epoch: strings.Repeat("a", 32), IntentSHA256: strings.Repeat("b", 64),
	}})
	if err = errors.Join(err, store.Close()); err != nil {
		t.Fatal(err)
	}
	return root, token
}

// restartAnswered runs the command against an owner that gives this answer.
func restartAnswered(t *testing.T, root, token string, answer error) restartReply {
	t.Helper()
	client := filepath.Join(t.TempDir(), "pueue")
	executable.WriteExecutable(t, client, "#!/bin/sh\nexit 64\n")
	executable.WriteExecutable(t, client+"d", "#!/bin/sh\nexit 64\n")
	runtime := restartcommand.Runtime{
		Options: func() pueue.Options { return pueue.Options{} },
		Lookup:  func() installation.ExecutableLookup { return installation.ExecutableLookup{InitialExecutable: client} },
		Routing: func() configuration.OwnerRouting { return answeringOwner{answer: answer} },
		Open: func(ctx context.Context, root string, _ bool) (*taskdir.Store, error) {
			return taskdir.OpenStoreWithPredicatesContext(ctx, root, predicate.Default())
		},
	}
	result, code, err := runtime.Restart(commandinput.Values{Root: root, SupervisorOptions: commandinput.SupervisorOptions{SupervisorFromStartup: token}})
	if !errors.Is(err, answer) {
		t.Fatalf("answer %v lost in %v", answer, err)
	}
	return restartReply{code, result.SupervisorControl, err.Error()}
}

func TestRefusedRestartNamesTheEntry(t *testing.T) {
	root, token := restartRoot(t)
	refused := errors.New("owner refused the restart")
	before := restartAnswered(t, root, token, refused)
	if before.code != 1 || before.control.NextAction != "stop_and_report" || before.control.FirstBlocker != nil {
		t.Fatalf("exit %d, %+v: %s", before.code, before.control, before.message)
	}
	if err := os.MkdirAll(filepath.Join(root, "workspaces", "odd"), 0o700); err != nil {
		t.Fatal(err)
	}
	named := restartAnswered(t, root, token, refused)
	if named.code != 1 || named.control.NextAction != "stop_and_report" || named.control.FirstBlocker == nil || named.control.FirstBlocker.Entry != "workspaces/odd" {
		t.Fatalf("exit %d, %+v: %s", named.code, named.control, named.message)
	}
	if !strings.HasPrefix(named.message, before.message) || !strings.Contains(named.message, "move it out of the state root") || strings.Contains(named.message, root) {
		t.Fatalf("error = %q after %q", named.message, before.message)
	}
}

// A busy owner only asks for a later attempt, which will find the entry.
func TestBusyRestartDoesNotLookForAnEntry(t *testing.T) {
	root, token := restartRoot(t)
	if err := os.MkdirAll(filepath.Join(root, "workspaces", "odd"), 0o700); err != nil {
		t.Fatal(err)
	}
	busy := restartAnswered(t, root, token, infraprotocol.ErrOwnerBusy)
	if busy.code != 3 || busy.control.NextAction != "retry_later" || busy.control.FirstBlocker != nil {
		t.Fatalf("exit %d, %+v: %s", busy.code, busy.control, busy.message)
	}
}
