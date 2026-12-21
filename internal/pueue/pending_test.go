package pueue

import (
	"errors"
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
)

func TestAwaitReadyPendingClassifiesCompletedStatusCapture(t *testing.T) {
	for _, tc := range []struct {
		name    string
		err     error
		wantErr error
	}{
		{name: "malformed status", err: protocol.ErrUnknown, wantErr: protocol.ErrBinding},
		{name: "record limit", err: protocol.ErrControlLimit, wantErr: commandstatus.ErrStatusControlLimit},
		{name: "wrapped record limit", err: errors.Join(protocol.ErrUnknown, protocol.ErrControlLimit), wantErr: commandstatus.ErrStatusControlLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pendingResult := CommandResult{
				Stderr:   []byte("finished status probe"),
				Started:  true,
				PID:      1234,
				ExitCode: 0,
				Err:      tc.err,
			}
			pendingResult.SetSnapshot(queuestatus.QueueSnapshot{})
			pending := transport.NewCompletedPending([]string{"finite-supervisor", "status", "--json"}, pendingResult)
			got, err := awaitReadyPending(t.Context(), nil, pending)
			if !errors.Is(err, tc.wantErr) || !errors.Is(err, tc.err) {
				t.Fatalf("completed status error = %v, want classification %v and cause %v", err, tc.wantErr, tc.err)
			}
			if transport.PendingFrom(err) != nil {
				t.Fatalf("completed status was reported in flight: %v", err)
			}
			settled, done := pending.Result()
			if !done {
				t.Fatal("completed fixture became unfinished")
			}
			if got.PID != settled.PID || got.Started != settled.Started || got.ExitCode != settled.ExitCode || string(got.Stderr) != string(settled.Stderr) {
				t.Fatalf("readiness lost settled process evidence: got=%+v want=%+v", got, settled)
			}
			gotSnapshot, gotSnapshotOK := got.Snapshot()
			wantSnapshot, wantSnapshotOK := settled.Snapshot()
			if !gotSnapshotOK || !wantSnapshotOK || !reflect.DeepEqual(gotSnapshot, wantSnapshot) {
				t.Fatalf("readiness lost its status snapshot: got=%+v want=%+v", gotSnapshot, wantSnapshot)
			}
		})
	}
}
