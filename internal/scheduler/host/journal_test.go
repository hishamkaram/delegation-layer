package host

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/hostgate"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/statefixture"

	hostjournal "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/journal"
	hostwire "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/wire"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/controlfixture"
)

type postLinkFault struct {
	faultfixture.BaseFaultInjector
	fault     error
	remaining atomic.Bool
}

func (f *postLinkFault) OnPostLinkDirBarrier(path string) error {
	if filepath.Base(path) == hostjournal.StopName(1) && f.remaining.CompareAndSwap(true, false) {
		return f.fault
	}
	return nil
}

func journalFor(t *testing.T) *taskdir.ControlDir {
	t.Helper()
	return journalForStore(t, statefixture.StateStore(t))
}

func journalForStore(t *testing.T, store *taskdir.Store) *taskdir.ControlDir {
	t.Helper()
	lease, err := AcquireHostLease(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := lease.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	journal, err := store.OpenSchedulerHostContext(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := journal.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return journal
}

func TestHostStopFenceReadbackRetainsAmbiguousPublicationFault(t *testing.T) {
	store := statefixture.StateStore(t)
	journal := journalForStore(t, store)
	fault := errors.New("stop directory durability fault")
	injector := &postLinkFault{fault: fault}
	injector.remaining.Store(true)
	store.SetFaultInjector(injector)
	record := hostjournal.Stop{RootID: store.RootID, Epoch: "0123456789abcdef0123456789abcdef", Host: protocol.Identity{PID: 1, StartToken: "exact"}}
	committed, err := hostjournal.Publish(t.Context(), journal, hostjournal.StopName(1), record)
	if !committed || !errors.Is(err, fault) {
		t.Fatalf("matching readback/barrier lost original fault: committed=%t err=%v", committed, err)
	}
	var stored hostjournal.Stop
	if err = controlfixture.Read(journal, hostjournal.StopName(1), &stored); err != nil || stored != record {
		t.Fatalf("wrong stop fence: %+v %v", stored, err)
	}
	conflict := record
	conflict.Epoch = "fedcba9876543210fedcba9876543210"
	committed, err = hostjournal.Publish(t.Context(), journal, hostjournal.StopName(1), conflict)
	if committed || !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("conflicting fence acknowledged: %t %v", committed, err)
	}
}

func TestHostStopWaitsForAcceptedResponseWriteBeforeShutdown(t *testing.T) {
	fault := errors.New("accepted response was lost with a concrete writer fault")
	assertAcceptedResponseWrite(t, fault, fault)
}

func TestHostLostReplyTransportDoesNotPoisonShutdown(t *testing.T) {
	assertAcceptedResponseWrite(t, io.EOF, nil)
}

func assertAcceptedResponseWrite(t *testing.T, writeFault, wantErr error) {
	t.Helper()
	journal := journalFor(t)
	s := &service{journal: journal, epoch: hostjournal.Epoch{RootID: "root", Epoch: "0123456789abcdef0123456789abcdef", Sequence: 1, Host: protocol.Identity{PID: 1, StartToken: "exact"}}}
	responses := make(chan controlResponse, 1)
	served := make(chan error, 1)
	request := controlRequest{request: hostwire.Request{Action: "stop"}, reply: responses, served: served}
	type result struct {
		stop bool
		err  error
	}
	done := make(chan result, 1)
	joined := make(chan struct{})
	go func() {
		defer close(joined)
		stop, err := s.control(context.Background(), request)
		done <- result{stop, err}
	}()
	t.Cleanup(func() {
		select {
		case served <- nil:
		default:
		}
		hostgate.Receive(t, joined)
	})
	response := hostgate.Receive(t, responses)
	if !response.Accepted || !response.Status.StopAccepted {
		t.Fatalf("durable stop not accepted: %+v", response)
	}
	var saved hostjournal.Stop
	if err := controlfixture.Read(journal, hostjournal.StopName(1), &saved); err != nil || saved.Epoch != s.epoch.Epoch {
		t.Fatalf("stop accepted without exact durable fence: %+v %v", saved, err)
	}
	select {
	case early := <-done:
		t.Fatalf("shutdown overtook response writer: %+v", early)
	default:
	}
	served <- writeFault
	finished := hostgate.Receive(t, done)
	if !finished.stop || !errors.Is(finished.err, wantErr) {
		t.Fatalf("lost response lost stop/error authority: %+v", finished)
	}
}

// namesReader answers the journal listing with namesErr.
type namesReader struct{ namesErr error }

func (r namesReader) SchedulerHostRecordNamesContext(context.Context) ([]string, error) {
	return nil, r.namesErr
}

func (namesReader) ReadSchedulerHostRecordContext(context.Context, string) ([]byte, error) {
	return nil, os.ErrNotExist
}

// Only a pure missing journal means no host epoch. A listing interrupted by
// its context, or failing beside ENOENT, is reported instead of hidden.
func TestReadLatestReportsInterruptedListing(t *testing.T) {
	if _, present, err := hostjournal.ReadLatest(t.Context(), namesReader{namesErr: os.ErrNotExist}, "root"); present || err != nil {
		t.Fatalf("missing journal = %t, %v; want absent", present, err)
	}
	for _, namesErr := range []error{
		errors.Join(os.ErrNotExist, context.Canceled),
		errors.Join(os.ErrNotExist, context.DeadlineExceeded),
		errors.Join(os.ErrNotExist, os.ErrClosed),
	} {
		if _, present, err := hostjournal.ReadLatest(t.Context(), namesReader{namesErr: namesErr}, "root"); present || !errors.Is(err, namesErr) {
			t.Errorf("listing %v = %t, %v; want the failure reported", namesErr, present, err)
		}
	}
}
