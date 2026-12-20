package pueue

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/queuefixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/rootfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/socketfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestPublishedPrivateProbeTransportKeepsLogicalGeneration(t *testing.T) {
	for _, supplied := range []bool{true, false} {
		t.Run(map[bool]string{true: "explicit transport", false: "recorded daemon alias"}[supplied], func(t *testing.T) {
			testPublishedPrivateProbeTransport(t, supplied)
		})
	}
}

func testPublishedPrivateProbeTransport(t *testing.T, supplied bool) {
	t.Helper()
	fixture, original := supervisorLeaseTestBind(t)
	listener := socketfixture.Listen(t, original.Binding().Endpoint)
	t.Cleanup(func() {
		if err := listener.Close(); err != nil {
			t.Error(err)
		}
	})
	candidate := filepath.Join(testsupport.CanonicalTemp(t), "pueued")
	supervisorfixture.WriteExecutable(t, candidate, supervisorfixture.Daemon)
	if err := os.Remove(fixture.DaemonPath); err != nil {
		t.Fatal(err)
	}
	clientPath, daemonPath := fixture.ClientPath, candidate
	if !supplied {
		if err := os.Symlink(candidate, fixture.DaemonPath); err != nil {
			t.Fatal(err)
		}
		clientPath, daemonPath = "", ""
	}
	before := fixturefiles.Tree(t, fixture.StateRoot)
	client, ready, err := ProbePrivateEndpointWithGate(t.Context(), clientPath, daemonPath, fixture.StateRoot, Options{}, func(_ context.Context, observed *Client) (bool, error) {
		return observed.Binding() == original.Binding(), nil
	})
	supervisorLeaseTestSettleClient(t, client, err)
	requirePublishedProbeTransport(t, supplied, original.Binding(), candidate, client, ready, err)
	if !maps.Equal(before, fixturefiles.Tree(t, fixture.StateRoot)) {
		t.Fatal("transport probe changed published generation state")
	}
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
}

func requirePublishedProbeTransport(t *testing.T, supplied bool, original supervisorref.SupervisorRef, candidate string, client *Client, ready bool, err error) {
	t.Helper()
	if supplied {
		if err != nil || !ready || client == nil {
			t.Fatalf("installed daemon transport did not observe published endpoint: ready=%t err=%v", ready, err)
		}
		if client.Binding() != original || client.RuntimeBinding().DaemonExecutable != candidate || client.RuntimeBinding().ClientExecutable != original.ClientExecutable {
			t.Fatalf("transport changed logical generation or runtime selection: binding=%+v runtime=%+v", client.Binding(), client.RuntimeBinding())
		}
	} else if client == nil || ready || err != nil || client.Binding() == original {
		t.Fatalf("recorded daemon replacement bypassed the logical-generation gate without supplied transport: client=%t ready=%t err=%v", client != nil, ready, err)
	}
}

func TestAttemptPrivateRecoveryDaemonTransportPreservesPublishedState(t *testing.T) {
	for _, changed := range []string{"missing daemon", "recorded daemon alias"} {
		t.Run(changed, func(t *testing.T) {
			testAttemptPrivateRecoveryDaemonTransport(t, changed)
		})
	}
}

func testAttemptPrivateRecoveryDaemonTransport(t *testing.T, changed string) {
	t.Helper()
	fixture := newCompletedPrivateSuccessorTestFixture(t, true)
	saved := fixture.successor
	directory := filepath.Join(fixture.base, "selected-daemon")
	rootfixture.Directory(t, directory)
	candidate := filepath.Join(directory, "pueued")
	supervisorfixture.WriteExecutable(t, candidate, supervisorfixture.Daemon)
	fixturefiles.Remove(t, saved.DaemonExecutable)
	if changed == "recorded daemon alias" {
		if err := os.Symlink(candidate, saved.DaemonExecutable); err != nil {
			t.Fatal(err)
		}
	}
	status := queuefixture.StatusPayload(t, map[string]any{
		"42": queuefixture.StatusJob(42, "retained queued task", map[string]any{"Queued": map[string]any{"enqueued_at": queuefixture.StatusTime}}),
	}, map[string]any{"default": map[string]any{"status": "Running", "parallel_tasks": 0}})
	fixturefiles.WriteBytes(t, filepath.Join(fixture.stateRoot, privatepath.SupervisorDirectory, "test-status.json"), status)
	before := fixturefiles.Tree(t, fixture.stateRoot)
	recovery, err := AttemptPrivateRecovery(t.Context(), fixture.stateRoot, saved, saved.ClientExecutable, candidate, fixture.options)
	client := recovery.Client()
	if client != nil {
		fixture.setCleanupClient(client)
	}
	assertPrivateRecoverySucceeded(t, recovery, err)
	if client.Binding() != saved {
		t.Fatalf("saved recovery changed published logical binding: got=%+v want=%+v", client.Binding(), saved)
	}
	wantRuntime := saved
	wantRuntime.DaemonExecutable = candidate
	if client.RuntimeBinding() != wantRuntime {
		t.Fatalf("saved recovery changed recorded client or selected daemon transport: got=%+v want=%+v", client.RuntimeBinding(), wantRuntime)
	}
	if !maps.Equal(before, fixturefiles.Tree(t, fixture.stateRoot)) {
		t.Fatal("live saved recovery changed generation, history or queued task state")
	}
	supervisorfixture.AssertStarts(t, fixture.stateRoot, 2)
}
