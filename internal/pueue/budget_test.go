package pueue

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/configrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/managedconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/rootfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/transporttest"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestProbePrivateWithGateRetainsLeaseThroughGate(t *testing.T) {
	fixture, original := supervisorLeaseTestBind(t)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	entered := make(chan struct{})
	release := make(chan struct{})
	releaseGate := sync.OnceFunc(func() { close(release) })
	done := make(chan struct{})
	var client *Client
	var ready bool
	var probeErr error
	t.Cleanup(func() {
		releaseGate()
		cancel()
		<-done
		supervisorLeaseTestSettleClient(t, client, probeErr)
	})
	go func() {
		client, ready, probeErr = ProbePrivateWithGate(ctx, fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: 10 * time.Second}, func(gateContext context.Context, _ *Client, _ queuestatus.QueueSnapshot) (bool, error) {
			close(entered)
			select {
			case <-release:
				return true, nil
			case <-gateContext.Done():
				return false, gateContext.Err()
			}
		})
		close(done)
	}()
	select {
	case <-entered:
	case <-done:
		t.Fatalf("probe returned before gate entry: ready=%t err=%v", ready, probeErr)
	case <-ctx.Done():
		t.Fatalf("probe gate did not enter within its setup bound: %v", ctx.Err())
	}

	supervisorLeaseTestBlocked(t, fixture.StateRoot, WithBootstrapLock)
	releaseGate()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatalf("probe did not return after releasing its gate: %v", ctx.Err())
	}
	if probeErr != nil || !ready || client == nil {
		t.Fatalf("healthy gated probe failed: client=%v ready=%t err=%v", client, ready, probeErr)
	}
	if client.Binding() != original.Binding() {
		t.Fatalf("gated probe changed generation: got=%+v want=%+v", client.Binding(), original.Binding())
	}
	transitionEntered := false
	if err := WithBootstrapLock(ctx, fixture.StateRoot, func() error {
		transitionEntered = true
		return nil
	}); err != nil || !transitionEntered {
		t.Fatalf("gate completion retained its lease: entered=%t err=%v", transitionEntered, err)
	}
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
}

func TestProbePrivateGroupsLeavesFreshStateUntouched(t *testing.T) {
	stateRoot := filepath.Join(testsupport.CanonicalTemp(t), "state")
	client, ready, err := ProbePrivateGroupsWithGate(t.Context(), "/missing/pueue", "/missing/pueued", stateRoot, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: time.Second}, nil)
	if err != nil || ready || client != nil {
		t.Fatalf("fresh private probe = client=%v ready=%t err=%v, want nil false nil", client, ready, err)
	}
	if _, statErr := os.Stat(stateRoot); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("shared private probe provisioned fresh state root: %v", statErr)
	}
}

func TestPrivateProbeOptionsPreservesCallerControlDeadline(t *testing.T) {
	caller, cancelCaller := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancelCaller()
	wantDeadline, bounded := caller.Deadline()
	if !bounded {
		t.Fatal("caller control context has no deadline")
	}

	probe, cancelProbe, options, err := privateProbeOptions(caller, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: time.Second})
	if err != nil {
		t.Fatalf("prepare bounded probe options: %v", err)
	}
	defer cancelProbe()
	gotDeadline, bounded := probe.Deadline()
	if !bounded || !gotDeadline.Equal(wantDeadline) {
		t.Fatalf("probe deadline=%v bounded=%t, want caller deadline %v", gotDeadline, bounded, wantDeadline)
	}
	if options.ObservationTimeout != time.Second {
		t.Fatalf("probe changed per-command observation timeout: got=%s want=%s", options.ObservationTimeout, time.Second)
	}
}

func TestProbePrivateDefersIdentityPublicationToExclusivePrepare(t *testing.T) {
	fixture, original := supervisorLeaseTestBind(t)
	saved := original.Binding()
	successor, pendingData := probeScopeTestStagePublication(t, fixture.StateRoot, original)
	daemonBefore := supervisorfixture.ReadIdentity(t, fixture.StateRoot)

	probeScopeTestNotReady(t, fixture, nil)
	if got := fixturefiles.Read(t, identityrecord.PublicationPath(fixture.StateRoot)); !bytes.Equal(got, pendingData) {
		t.Fatalf("shared probe modified the pending publication: got=%s want=%s", got, pendingData)
	}
	probeScopeTestPublishedBinding(t, fixture.StateRoot, saved)
	if got := supervisorfixture.ReadIdentity(t, fixture.StateRoot); got != daemonBefore {
		t.Fatalf("shared probe changed daemon identity: got=%+v want=%+v", got, daemonBefore)
	}
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)

	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	var prepared *Client
	err := WithBootstrapLock(ctx, fixture.StateRoot, func() error {
		var prepareErr error
		prepared, prepareErr = PreparePrivateWithLock(ctx, fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: 10 * time.Second})
		return prepareErr
	})
	supervisorLeaseTestSettleClient(t, prepared, err)
	if err != nil || prepared == nil {
		t.Fatalf("exclusive preparation did not finish the existing publication: client=%v err=%v", prepared, err)
	}
	if !supervisorref.SameSupervisorIdentity(prepared.Binding(), successor) {
		t.Fatalf("exclusive preparation bound the wrong generation: got=%+v want=%+v", prepared.Binding(), successor)
	}
	probeScopeTestPublishedBinding(t, fixture.StateRoot, successor)
	supervisorfixture.AssertBinding(t, fixture.StateRoot, successor)
	fixturefiles.AssertMissing(t, identityrecord.PublicationPath(fixture.StateRoot))
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
}

func TestProbePrivateDoesNotRecreateMissingDataDirectory(t *testing.T) {
	fixture, original := supervisorLeaseTestBind(t)
	dataPath := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "data")
	// Remove, rather than RemoveAll, also establishes that the fixture's data
	// directory is empty before applying the fault.
	if removeErr := os.Remove(dataPath); removeErr != nil {
		t.Fatal(removeErr)
	}

	probeScopeTestNotReady(t, fixture, nil)
	fixturefiles.AssertMissing(t, dataPath)
	probeScopeTestPublishedBinding(t, fixture.StateRoot, original.Binding())
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
}

func TestProbePrivateRejectsRegularDataPathWithIndependentCredentials(t *testing.T) {
	fixture := supervisorfixture.New(t)
	base := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory)
	rootfixture.Directory(t, base)
	callback := supervisorfixture.InstalledCallback(t, fixture.StateRoot)
	config := strings.Replace(managedconfig.YAML(base, filepath.Join(base, "run", "pueue.sock"), callback),
		"  shared_secret_path: "+strconv.Quote(filepath.Join(base, "data", "shared_secret")),
		strings.Join([]string{
			"  shared_secret_path: " + strconv.Quote(filepath.Join(base, "shared_secret")),
			"  daemon_cert: " + strconv.Quote(filepath.Join(base, "daemon.cert")),
			"  daemon_key: " + strconv.Quote(filepath.Join(base, "daemon.key")),
		}, "\n"), 1)
	if err := os.WriteFile(supervisorroot.ConfigPath(fixture.StateRoot), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	original, err := BindPrivate(ctx, fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: 10 * time.Second, PrivateTerminalEventRunner: callback, DaemonWaitOwner: privateFixtureDaemonWaitOwner(t)})
	supervisorLeaseTestSettleClient(t, original, err)
	if err != nil {
		t.Fatalf("bind healthy fixture with credentials outside data: %v", err)
	}
	dataPath := filepath.Join(base, "data")
	if removeErr := os.Remove(dataPath); removeErr != nil {
		t.Fatal(removeErr)
	}
	fileData := []byte("regular file at the configured data directory\n")
	if writeErr := os.WriteFile(dataPath, fileData, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	resolution, err := original.resolution()
	if err != nil {
		t.Fatal(err)
	}
	// Keep config/isolation validation successful after the fault: credentials
	// under data would instead fail with ENOTDIR and mask the directory check.
	if _, err := configrecord.Read(original.Binding().ConfigPath, base, resolution); err != nil {
		t.Fatalf("fixture masks the directory-type check with an invalid config: %v", err)
	}

	probeScopeTestNotReady(t, fixture, protocol.ErrConfiguration)
	if got := fixturefiles.Read(t, dataPath); !bytes.Equal(got, fileData) {
		t.Fatalf("probe changed the regular data file: got=%q want=%q", got, fileData)
	}
	probeScopeTestPublishedBinding(t, fixture.StateRoot, original.Binding())
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
}

func probeScopeTestNotReady(t *testing.T, fixture supervisorfixture.Paths, wantErr error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	gateEntered := false
	client, ready, err := ProbePrivateWithGate(ctx, fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: 10 * time.Second}, func(context.Context, *Client, queuestatus.QueueSnapshot) (bool, error) {
		gateEntered = true
		return true, nil
	})
	supervisorLeaseTestSettleClient(t, client, err)
	if client != nil || ready || gateEntered || !errors.Is(err, wantErr) {
		t.Fatalf("probe admitted an incomplete supervisor: client=%v ready=%t gate=%t err=%v wantErr=%v", client, ready, gateEntered, err, wantErr)
	}
}

func probeScopeTestStagePublication(t *testing.T, stateRoot string, current *Client) (supervisorref.SupervisorRef, []byte) {
	t.Helper()
	saved := current.Binding()
	fixturefiles.Append(t, saved.ConfigPath, "\n# pending comment-only successor\n")
	successor, err := current.readBinding()
	if err != nil {
		t.Fatal(err)
	}
	if successor.ConfigDigest == saved.ConfigDigest || successor.ResolvedConfigSHA256 != saved.ResolvedConfigSHA256 || successor.Endpoint != saved.Endpoint {
		t.Fatalf("comment changed more than the config bytes: saved=%+v successor=%+v", saved, successor)
	}
	pendingData, err := controlrecord.MarshalCanonical(identityrecord.Publication{
		SchemaVersion: task.SchemaVersion,
		Binding:       successor,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := recordfile.Publish(filepath.Dir(saved.ConfigPath), identityrecord.PublicationPath(stateRoot), pendingData); err != nil {
		t.Fatal(err)
	}
	if pending, found, err := identityrecord.ReadPublication(stateRoot); err != nil || !found || pending.Binding != successor {
		t.Fatalf("publication fixture is not a valid pending successor: found=%t pending=%+v err=%v", found, pending, err)
	}
	return successor, pendingData
}

func probeScopeTestPublishedBinding(t *testing.T, stateRoot string, want supervisorref.SupervisorRef) {
	t.Helper()
	got, found, err := bindingrecord.Read(stateRoot)
	if err != nil || !found || got != want {
		t.Fatalf("unexpected published supervisor: found=%t got=%+v want=%+v err=%v", found, got, want, err)
	}
}

func TestProbePrivateGateRetainsLeaseForPendingStatus(t *testing.T) {
	owner := newPrivateStatusFixture(t)
	ctx, cancelBind := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancelBind()
	fixture, _ := owner.bind(t, ctx, Options{ObservationTimeout: 10 * time.Second})
	started, release := filepath.Join(owner.base, "started"), owner.releasePath
	client, ready, err := ProbePrivateWithGate(t.Context(), fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: 10 * time.Second, DaemonWaitOwner: owner}, func(ctx context.Context, current *Client, _ queuestatus.QueueSnapshot) (bool, error) {
		owner.capture(current, nil)
		faultContext, cancel := context.WithCancel(ctx)
		defer cancel()
		current.options.Environment = append(os.Environ(), "PRIVATE_STATUS_STARTED="+started, "PRIVATE_STATUS_RELEASE="+release)
		current.options.Observer = func(event protocol.CommandEvent) {
			if event.Stage == "started" && strings.Contains("\x00"+strings.Join(event.Argv, "\x00")+"\x00", "\x00status\x00") {
				cancel()
			}
		}
		_, statusErr := current.Snapshot(faultContext)
		return statusErr == nil, statusErr
	})
	owner.capture(client, err)
	pending := transport.PendingFrom(err)
	if client != nil || ready || pending == nil {
		t.Fatalf("gate lost its pending status command: client=%v ready=%t err=%v", client, ready, err)
	}
	supervisorLeaseTestBlocked(t, fixture.StateRoot, WithBootstrapLock)
	releasePrivateStatus(t, release)
	transporttest.WaitPending(t, pending)
	supervisorLeaseTestEnters(t, fixture.StateRoot, WithBootstrapLock)
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
}
