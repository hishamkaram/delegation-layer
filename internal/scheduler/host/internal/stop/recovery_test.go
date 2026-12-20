package stop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	hostjournal "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/journal"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/stopassert"
	hostwire "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/wire"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
)

// fencedStopReader serves one exact durable stop record and answers the
// closure read with closureErr, as an interrupted storage read can.
type fencedStopReader struct {
	stop       []byte
	stopErr    error
	closureErr error
}

func (r fencedStopReader) ReadSchedulerHostRecordContext(_ context.Context, name string) ([]byte, error) {
	if strings.HasPrefix(name, "stop") {
		return r.stop, r.stopErr
	}
	return nil, r.closureErr
}

func (fencedStopReader) VerifySchedulerHostRecordContext(context.Context, string, []byte) error {
	return nil
}

// A read interrupted by its context can join ENOENT with the context cause.
// That proves neither the stop's absence nor a storage fault, so an accepted
// stop stays pending, whichever fence read was interrupted (#259).
func TestInterruptedFenceReadKeepsAcceptedStopPending(t *testing.T) {
	epoch := hostjournal.Epoch{RootID: strings.Repeat("a", 32), Epoch: "0123456789abcdef0123456789abcdef", Host: protocol.Identity{PID: 1, StartToken: "exact"}}
	stop, err := controlrecord.MarshalCanonical(hostjournal.Stop{RootID: epoch.RootID, Epoch: epoch.Epoch, Host: epoch.Host})
	if err != nil {
		t.Fatal(err)
	}
	interrupted := errors.Join(os.ErrNotExist, context.DeadlineExceeded)
	response := hostwire.Response{Accepted: true, Status: hostwire.EncodeStatus(protocol.Status{State: "stopping", Epoch: epoch.Epoch, StopAccepted: true})}
	for _, tc := range []struct {
		name   string
		reader fencedStopReader
	}{
		{"closure-raw", fencedStopReader{stop: stop, closureErr: interrupted}},
		{"closure-wrapped", fencedStopReader{stop: stop, closureErr: fmt.Errorf("read closure: %w", interrupted)}},
		{"stop-raw", fencedStopReader{stopErr: interrupted}},
		{"stop-wrapped", fencedStopReader{stopErr: fmt.Errorf("read stop: %w", interrupted)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, recoverErr := Recover(t.Context(), tc.reader, epoch, response, io.EOF)
			stopassert.AcceptedPending(t, result, recoverErr)
			if result.Status.State == "no_host_observed" {
				t.Fatalf("interrupted read was reported as no host: %+v", result)
			}
		})
	}
	// A concrete storage fault beside ENOENT is not an interruption.
	closed := fencedStopReader{stop: stop, closureErr: errors.Join(os.ErrNotExist, os.ErrClosed)}
	if _, err = Recover(t.Context(), closed, epoch, response, io.EOF); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed store = %v, want the concrete fault reported", err)
	}
}
