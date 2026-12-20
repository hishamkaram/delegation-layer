package pueue

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/queuefixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/commandlog"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
)

func TestPublishedPrivateProbeKeepsPublishedResolution(t *testing.T) {
	fixture, original := supervisorLeaseTestBind(t)
	environment := []string{"HOME=" + filepath.Join(testsupport.CanonicalTemp(t), "new-home"), "PATH=" + os.Getenv("PATH")}
	resolution, err := pathcontext.FromEnvironment(environment)
	if err != nil {
		t.Fatal(err)
	}
	var versions, statuses atomic.Int64
	options := Options{Resolution: &resolution, Environment: environment, Observer: func(event protocol.CommandEvent) {
		if event.Stage != "entry" {
			return
		}
		if slices.Contains(event.Argv, "--version") {
			versions.Add(1)
		}
		if slices.Contains(event.Argv, "status") {
			statuses.Add(1)
		}
	}}
	client, ready, err := ProbePrivate(t.Context(), fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, options)
	supervisorLeaseTestSettleClient(t, client, err)
	if err != nil || !ready || client == nil {
		t.Fatalf("unchanged absolute endpoint rejected after resolution change: ready=%t err=%v", ready, err)
	}
	if client.Binding() != original.Binding() || client.RuntimeBinding() != original.RuntimeBinding() || versions.Load() != 0 || statuses.Load() != 1 {
		t.Fatalf("published resolution changed or skipped readiness: binding=%+v runtime=%+v versions=%d statuses=%d", client.Binding(), client.RuntimeBinding(), versions.Load(), statuses.Load())
	}
}

func TestPublishedPrivateProbeKeepsPublishedPairWhenSuccessorIsStaged(t *testing.T) {
	fixture, original := supervisorLeaseTestBind(t)
	candidateClient := filepath.Join(testsupport.CanonicalTemp(t), "pueue-successor")
	candidateDaemon := filepath.Join(testsupport.CanonicalTemp(t), "pueued-successor")
	supervisorfixture.WriteExecutable(t, candidateClient, supervisorfixture.Client+"\n# staged successor client\n")
	supervisorfixture.WriteExecutable(t, candidateDaemon, supervisorfixture.Daemon+"\n# staged successor daemon\n")
	if candidateClient == original.Binding().ClientExecutable || candidateDaemon == original.Binding().DaemonExecutable {
		t.Fatal("successor fixture did not change executable paths")
	}

	var versions atomic.Int64
	var commands atomic.Int64
	options := Options{Observer: func(event protocol.CommandEvent) {
		if event.Stage == "entry" {
			commands.Add(1)
			if slices.Contains(event.Argv, "--version") {
				versions.Add(1)
			}
		}
	}}
	client, ready, err := ProbePrivateGroupsWithGate(t.Context(), candidateClient, candidateDaemon, fixture.StateRoot, options, func(context.Context, *Client, queuestatus.QueueSnapshot) (bool, error) {
		return true, nil
	})
	supervisorLeaseTestSettleClient(t, client, err)
	if err != nil || !ready || client == nil {
		t.Fatalf("published generation was not reused with staged successor: client=%v ready=%t err=%v", client, ready, err)
	}
	if client.Binding() != original.Binding() {
		t.Fatalf("staged successor replaced the published generation: got=%+v want=%+v", client.Binding(), original.Binding())
	}
	if commands.Load() != 1 || versions.Load() != 0 {
		t.Fatalf("published group probe launched the wrong supervisor commands: commands=%d versions=%d", commands.Load(), versions.Load())
	}
}

func TestPublishedPrivateProbeAllowsCompatibleInstalledUpdates(t *testing.T) {
	for _, changed := range []string{"none", "client", "daemon"} {
		t.Run(changed, func(t *testing.T) {
			assertPublishedPrivateProbeVersion(t, changed)
		})
	}
}

func assertPublishedPrivateProbeVersion(t *testing.T, changed string) {
	t.Helper()
	fixture, _ := supervisorLeaseTestBind(t)
	if changed != "none" {
		path := fixture.ClientPath
		if changed == "daemon" {
			path = fixture.DaemonPath
		}
		source := supervisorfixture.Client
		if changed == "daemon" {
			source = supervisorfixture.Daemon
		}
		supervisorfixture.WriteExecutable(t, path, source+"\n# compatible installed update\n")
	}
	var versions atomic.Int64
	var statuses atomic.Int64
	options := Options{Observer: func(event protocol.CommandEvent) {
		if event.Stage != "entry" {
			return
		}
		if slices.Contains(event.Argv, "--version") {
			versions.Add(1)
		}
		if slices.Contains(event.Argv, "status") {
			statuses.Add(1)
		}
	}}
	client, ready, err := ProbePrivate(t.Context(), fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, options)
	supervisorLeaseTestSettleClient(t, client, err)
	if err != nil || !ready || statuses.Load() != 1 {
		t.Fatalf("compatible installed %s update lost readiness: ready=%t statuses=%d err=%v", changed, ready, statuses.Load(), err)
	}
	if versions.Load() != 0 {
		t.Fatalf("published probe repeated version discovery: %d", versions.Load())
	}
}

func TestBoundControlsDoNotRepeatVersionDiscovery(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	identity := testIdentity()
	queuefixture.WriteStatus(t, fake.statusPath, identity.RootID, identity.TaskID, 7, protocol.StateQueued)
	restored, err := NewClient(fake.client.Binding(), Options{Environment: fake.environment})
	if err != nil {
		t.Fatal(err)
	}
	for _, client := range []*Client{fake.client, restored} {
		if readyErr := client.Ready(t.Context()); readyErr != nil {
			t.Fatal(readyErr)
		}
		if _, snapshotErr := client.Snapshot(t.Context()); snapshotErr != nil {
			t.Fatal(snapshotErr)
		}
		observation, observeErr := client.Reconcile(t.Context(), identity)
		if observeErr != nil || !observation.Matched {
			t.Fatalf("bound control did not validate its queue response: observation=%+v err=%v", observation, observeErr)
		}
	}
	invocations := commandlog.Read(t, fake.logPath)
	if count := commandlog.Count(invocations, "--version"); count != 1 {
		t.Fatalf("expected only the initial version discovery, got %d probes", count)
	}
	if count := commandlog.Count(invocations, "status"); count != 6 {
		t.Fatalf("actual controls were skipped: got %d status commands", count)
	}
}
