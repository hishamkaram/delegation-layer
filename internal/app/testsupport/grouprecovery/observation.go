package grouprecovery

import (
	"bytes"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalcommand"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalpair"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalstate"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	supervisorgroup "github.com/hishamkaram/delegation-layer/internal/supervisor/group"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Observation struct {
	historyPath    string
	historyBefore  []byte
	startsBefore   []byte
	groupAdds      *atomic.Int32
	observerErrors <-chan error
}

func Observe(t *testing.T, files historicalpair.Files, options *pueue.Options, groupName string) Observation {
	t.Helper()
	historyPath := filepath.Join(files.Root, ".supervisor", "migration-history.json")
	historyBefore := testfile.Read(t, historyPath)
	startsBefore := testfile.Read(t, files.Starts)
	testfile.Write(t, files.Commands, nil)

	var groupAdds atomic.Int32
	observerErrors := make(chan error, 2)
	options.Observer = func(event queueprotocol.CommandEvent) {
		if event.Stage != "completed" || !historicalcommand.Contains(event.Argv, "group", "add") {
			return
		}
		groupAdds.Add(1)
		if updateErr := historicalqueue.AddGroup(files.Status, groupName); updateErr != nil {
			select {
			case observerErrors <- updateErr:
			default:
			}
		}
	}
	return Observation{
		historyPath:    historyPath,
		historyBefore:  historyBefore,
		startsBefore:   startsBefore,
		groupAdds:      &groupAdds,
		observerErrors: observerErrors,
	}
}

func (recovery Observation) RequireRestored(t *testing.T, store *taskdir.Store, admitted *pueue.Client, successor grouprecord.GroupRequestRecord, files historicalpair.Files, transition historicalstate.Transition) {
	t.Helper()
	if err := supervisorgroup.EnsureInspectionGroup(store, admitted, inspectioncontract.AdmissionTimeout); err != nil {
		t.Fatalf("fresh admission did not establish successor inspection group: %v", err)
	}
	select {
	case observerErr := <-recovery.observerErrors:
		t.Fatal(observerErr)
	default:
	}
	if got := recovery.groupAdds.Load(); got != 1 {
		t.Fatalf("successor inspection group add count=%d, want exactly one", got)
	}
	head, migrated, err := inspectiongroup.ReadGroupHead(t.Context(), store)
	if err != nil || !migrated || head != successor {
		t.Fatalf("recovered group head=%+v migrated=%t err=%v, want successor B", head, migrated, err)
	}
	recovery.requireArtifacts(t, files, transition)
}

func (recovery Observation) requireArtifacts(t *testing.T, files historicalpair.Files, transition historicalstate.Transition) {
	t.Helper()
	commands := string(testfile.Read(t, files.Commands))
	if !strings.Contains(commands, "B status\n") || strings.Contains(commands, "A ") || strings.Contains(commands, " shutdown\n") {
		t.Fatalf("recovery contacted the wrong generation or shut one down: %q", commands)
	}
	if !bytes.Equal(recovery.startsBefore, testfile.Read(t, files.Starts)) {
		t.Fatal("recovery launched another supervisor daemon")
	}
	if !bytes.Equal(recovery.historyBefore, testfile.Read(t, recovery.historyPath)) {
		t.Fatal("recovery created a second private migration edge")
	}
	transition.RequireRetiredJournal(t)
	transition.RequireActive(t)
}
