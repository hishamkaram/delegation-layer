package wire

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/guardian/internal/testsupport/wiretest"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestLifetimeCodecCallHonorsContext(t *testing.T) {
	workerConn, guardianConn := net.Pipe()
	wiretest.Cleanup(t, workerConn)
	wiretest.Cleanup(t, guardianConn)
	codec, err := New(workerConn)
	if err != nil {
		t.Fatal(err)
	}
	wiretest.Cleanup(t, codec)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	err = codec.CallContext(ctx, Message{Version: ProtocolVersion, Type: Hello, TaskID: strings.Repeat("b", 32)})
	if err == nil {
		t.Fatal("silent guardian did not bound the control call")
	}
}

func TestLifetimeCodecRejectsOversizedFrame(t *testing.T) {
	workerConn, guardianConn := net.Pipe()
	wiretest.Cleanup(t, workerConn)
	wiretest.Cleanup(t, guardianConn)
	codec, err := New(guardianConn)
	if err != nil {
		t.Fatal(err)
	}
	wiretest.Cleanup(t, codec)
	writeDone := make(chan error, 1)
	go func() {
		_, writeErr := workerConn.Write(append(make([]byte, controlrecord.MaxControlRecordSize), '\n'))
		writeDone <- errors.Join(writeErr, workerConn.Close())
	}()
	if _, err = codec.Receive(); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("oversized frame error = %v, want evidence fault", err)
	}
	if err = <-writeDone; err != nil && !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
}

func TestLifetimeReplyRequiresCodeOnlyForRefusal(t *testing.T) {
	request := Message{Version: ProtocolVersion, Type: Hello, TaskID: strings.Repeat("c", 32)}
	for _, reply := range []Reply{
		{Version: ProtocolVersion, Type: Hello, Accepted: true, Code: "unexpected"},
		{Version: ProtocolVersion, Type: Hello, Accepted: false},
	} {
		if err := validateLifetimeReply(reply, request); err == nil {
			t.Fatalf("invalid reply accepted: %+v", reply)
		}
	}
}
