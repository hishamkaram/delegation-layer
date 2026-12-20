package workerclient

import (
	"net"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/guardian/internal/testsupport/wiretest"
	guardianwire "github.com/hishamkaram/delegation-layer/internal/guardian/internal/wire"
)

func TestUnlimitedWorkerHelloUsesIndependentControlDeadline(t *testing.T) {
	worker, owner := net.Pipe()
	wiretest.Cleanup(t, worker)
	observed := &wiretest.DeadlineConn{Conn: worker, First: make(chan time.Time, 1)}
	id := strings.Repeat("a", 32)
	server := startLifetimeWireServer(t, owner, id, []lifetimeWireExpectation{{kind: guardianwire.Hello, accepted: true}})
	before := time.Now()
	client, err := NewWorkerClient(observed, &lifetimeWireScope{}, id, time.Time{}, lifetimeWireNoopLaunchGateFactory)
	if err != nil {
		t.Fatal(err)
	}
	closeClient := ownLifetimeWireClient(t, client)
	deadline := <-observed.First
	if deadline.Before(before.Add(10*time.Second)) || deadline.After(time.Now().Add(10*time.Second)) {
		t.Fatal("unlimited worker hello lost its finite control deadline")
	}
	if err = closeClient(); err != nil {
		t.Fatal(err)
	}
	if err = <-server; err != nil {
		t.Fatal(err)
	}
}
