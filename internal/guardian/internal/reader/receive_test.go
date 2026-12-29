package reader

import (
	"context"
	"net"
	"testing"
	"time"

	guardianwiretest "github.com/hishamkaram/delegation-layer/internal/guardian/internal/testsupport/wiretest"
	guardianwire "github.com/hishamkaram/delegation-layer/internal/guardian/internal/wire"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestLifetimeGuardianReaderUsesTaskDeadlineAndCancellation(t *testing.T) {
	serverConn, peerConn := net.Pipe()
	defer func() {
		if err := peerConn.Close(); err != nil {
			t.Errorf("close peer connection: %v", err)
		}
	}()
	conn := &guardianwiretest.DeadlineConn{Conn: serverConn, First: make(chan time.Time, 1)}
	codec, err := guardianwire.New(conn)
	if err != nil {
		t.Fatal(err)
	}
	taskDeadline := time.Now().Add(2 * time.Minute)
	receiveCtx, cancel := context.WithDeadline(context.Background(), taskDeadline)
	defer cancel()
	reader := Start(codec, receiveCtx)
	select {
	case got := <-conn.First:
		if got.Before(taskDeadline.Add(-time.Second)) || got.After(taskDeadline.Add(time.Second)) {
			t.Fatalf("receive deadline = %v, want task deadline %v", got, taskDeadline)
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("reader did not establish the task deadline")
	}
	cancel()
	select {
	case <-reader.done:
	case <-time.After(hanglimit.Duration):
		t.Fatal("reader did not stop when its context was canceled")
	}
}
