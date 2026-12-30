//go:build linux || darwin

package host

import (
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/hostgate"

	hostclient "github.com/hishamkaram/delegation-layer/internal/scheduler/host/client"
	hostcontrol "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/control"
	hostjournal "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/journal"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
)

// This exercises the existing native credential owner before its primitive is
// reused by supervisor infrastructure. It does not implement that transport.
func TestIndependentStartupPeerProof(t *testing.T) {
	config := testConfig(t, "hold")
	process := startHostFixture(t, config)
	query := queryFor(t, config)
	eventuallyStatus(t, query, func(status protocol.Status) bool { return status.Ready })
	epoch, present, err := hostjournal.ReadLatest(t.Context(), query.Store, query.Store.RootID())
	if err != nil || !present {
		t.Fatalf("published peer: present=%t err=%v", present, err)
	}
	if epoch.Host.PID == os.Getpid() {
		t.Fatal("peer proof requires a separate native process")
	}
	if _, err = hostcontrol.Contact(t.Context(), epoch, "status"); err != nil {
		t.Fatal(err)
	}
	wrongPID := epoch
	wrongPID.Host.PID = os.Getpid()
	if _, err = hostcontrol.Contact(t.Context(), wrongPID, "status"); !errors.Is(err, protocol.ErrIdentity) {
		t.Fatalf("wrong peer PID accepted: %v", err)
	}
	wrongStart := epoch
	wrongStart.Host.StartToken += "-different-incarnation"
	if _, err = hostcontrol.Contact(t.Context(), wrongStart, "status"); !errors.Is(err, protocol.ErrIdentity) {
		t.Fatalf("wrong peer start identity accepted: %v", err)
	}
	otherConfig := testConfig(t, "hold")
	otherProcess := startHostFixture(t, otherConfig)
	otherQuery := queryFor(t, otherConfig)
	eventuallyStatus(t, otherQuery, func(status protocol.Status) bool { return status.Ready })
	otherEpoch, present, err := hostjournal.ReadLatest(t.Context(), otherQuery.Store, otherQuery.Store.RootID())
	if err != nil || !present {
		t.Fatalf("replacement peer: present=%t err=%v", present, err)
	}
	replaced := epoch
	replaced.Endpoint = otherEpoch.Endpoint
	if _, err = hostcontrol.Contact(t.Context(), replaced, "status"); !errors.Is(err, protocol.ErrIdentity) {
		t.Fatalf("different endpoint owner accepted: %v", err)
	}
	finishIndependentPeerFixtures(t, []hostclient.Query{query, otherQuery}, []*fixtureProcess{process, otherProcess})
	t.Log("native Unix credentials: separate server peer PID/start validated, server authenticated same-UID client, stale incarnation and replacement endpoint refused; different-UID native execution unverified")
}

func finishIndependentPeerFixtures(t *testing.T, queries []hostclient.Query, processes []*fixtureProcess) {
	t.Helper()
	for _, check := range queries {
		status, observeErr := observeCompletedInstallation(t.Context(), check)
		if observeErr != nil || !status.Ready {
			t.Fatalf("refusal damaged live owner: ready=%t err=%v", status.Ready, observeErr)
		}
	}
	for index, check := range queries {
		result, stopErr := hostclient.Stop(t.Context(), check)
		if stopErr != nil || !result.Stopped {
			t.Fatalf("peer fixture stop: %+v %v", result, stopErr)
		}
		hostgate.Receive(t, processes[index].done)
	}
}
