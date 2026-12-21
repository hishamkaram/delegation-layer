package retargeting

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalcommand"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Proposal describes the A-to-B edge and the selected replacement C.
type Proposal struct {
	Legacy, Accepted grouprecord.GroupRequestRecord
	Client, Daemon   string
}

func (proposal Proposal) Prepare(t *testing.T, owner *componentfixture.Owner, store *taskdir.Store, setup pueue.Options, appendProposal bool) grouprecord.GroupRequestRecord {
	t.Helper()
	selected := proposal.Accepted
	err := pueue.WithBootstrapLockContext(t.Context(), store.Root, func(ctx context.Context) error {
		options := componentfixture.PublicationOptions(t, store.Root, owner, setup)
		client, prepareErr := pueue.PreparePrivateForMigrationWithLock(ctx, proposal.Client, proposal.Daemon, store.Root, options)
		owner.OwnClient(client, prepareErr)
		if prepareErr != nil {
			return prepareErr
		}
		selected.Supervisor = client.Binding()
		var proposalErr error
		if appendProposal {
			proposalErr = inspectiongroup.PrepareGroupMigration(ctx, store, proposal.Legacy, selected)
			if proposalErr == nil {
				// Replay the exact C append before ordinary migration resumes B's
				// still-prepared private journal.
				proposalErr = inspectiongroup.PrepareGroupMigration(ctx, store, proposal.Legacy, selected)
			}
		}
		return errors.Join(proposalErr, client.CloseAfterPending(proposalErr))
	})
	if err != nil {
		t.Fatal(err)
	}
	return selected
}

func BeforeShutdown(t *testing.T, store *taskdir.Store, selected supervisorref.SupervisorRef, options *pueue.Options) func() {
	t.Helper()
	faults := make(chan error, 1)
	options.Observer = func(event queueprotocol.CommandEvent) {
		if event.Stage != "entry" || !historicalcommand.Contains(event.Argv, "shutdown") {
			return
		}
		proposals, err := inspectiongroup.PreparedGroupMigrationSuccessors(t.Context(), store)
		found := false
		for _, proposal := range proposals {
			found = found || proposal == selected
		}
		if err == nil && !found {
			err = errors.New("predecessor shutdown entered before selected C inspection proposal was durable")
		}
		if err != nil {
			select {
			case faults <- err:
			default:
			}
		}
	}
	return func() {
		select {
		case err := <-faults:
			t.Fatal(err)
		default:
		}
	}
}

func Capture(t *testing.T, root string) map[string][]byte {
	t.Helper()
	directory := filepath.Join(root, "inspection-group")
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	proposals := make(map[string][]byte)
	for _, entry := range entries {
		if entry.Name() == "migration.json" || strings.HasPrefix(entry.Name(), "migration-") {
			path := filepath.Join(directory, entry.Name())
			proposals[path] = testfile.Read(t, path)
		}
	}
	if len(proposals) == 0 {
		t.Fatal("fixture did not publish an immutable B proposal")
	}
	return proposals
}

func RequireUnchanged(t *testing.T, proposals map[string][]byte) {
	t.Helper()
	for path, before := range proposals {
		if !bytes.Equal(before, testfile.Read(t, path)) {
			t.Fatalf("retargeting rewrote retained inspection proposal %s", path)
		}
	}
}

func RequireIncomplete(t *testing.T, store *taskdir.Store, legacy, proposal grouprecord.GroupRequestRecord) {
	t.Helper()
	if complete, err := inspectiongroup.GroupMigrationComplete(t.Context(), store, legacy, proposal); err != nil || complete {
		t.Fatalf("missing B was completed: complete=%t err=%v", complete, err)
	}
}

func RequireCompleted(t *testing.T, store *taskdir.Store, legacy, selected grouprecord.GroupRequestRecord, startsPath string) {
	t.Helper()
	active, found, err := bindingrecord.Read(store.Root)
	if err != nil || !found || active != selected.Supervisor {
		t.Fatalf("installed C was not published: found=%t active=%+v want=%+v err=%v", found, active, selected.Supervisor, err)
	}
	if complete, completeErr := inspectiongroup.GroupMigrationComplete(t.Context(), store, legacy, selected); completeErr != nil || !complete {
		t.Fatalf("exact A-to-C inspection edge did not complete: complete=%t err=%v", complete, completeErr)
	}
	if starts := string(testfile.Read(t, startsPath)); starts != "A\nC\n" {
		t.Fatalf("retargeted migration started an unexpected daemon: %q", starts)
	}
}
