package inspectionpeer

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/stoppeer"

	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"golang.org/x/sys/unix"
)

func New(t *testing.T, ctx context.Context, store *taskdir.Store, pin taskdir.RootPin, operation infraupgrade.UpgradeOperationID, action infraupgrade.UpgradeAction) (infrastartup.StartupReference, infralaunch.LaunchContextReference, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	selected := infralaunch.LaunchContext{Protocol: infraprotocol.RecordProtocolVersion, Root: store.Root, RootID: store.RootID, OS: runtime.GOOS, SupervisorExecutable: "/fixture/pueue", ControlEnvironment: []string{}, MaintenanceEnvironment: []string{}}
	reference, err := infrastructure.StageLaunchContext(ctx, store, selected)
	if err != nil {
		t.Fatal(err)
	}
	boot, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	intent := infrastartup.StartupIntent{Protocol: infraprotocol.RecordProtocolVersion, Sequence: 1, Epoch: strings.Repeat("a", 32), Inputs: infrastartup.StartupInputs{Kind: infrastartup.StartupRootOwner, Root: pin.Root(), RootID: pin.RootID(), BootID: boot, RootDevice: pin.Device(), RootInode: pin.Inode(), Artifacts: infrastartup.Artifacts{Runner: applaunch.Executable(t)}, Context: reference}, AcceptedAt: time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano), Deadline: time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano)}
	intent.InputsSHA256, err = intent.Inputs.Digest()
	if err != nil {
		t.Fatal(err)
	}
	startup, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		t.Fatal(err)
	}
	stops, contacts := new(atomic.Int32), new(atomic.Int32)
	endpoint := serveUpgradeInspectionPeer(t, ctx, pin, startup, operation, action, stops, contacts)
	lease, acquired, err := infrastructure.TryAcquireLease(ctx, filepath.Join(store.Root, ".infrastructure-owner.lock"))
	if err != nil || !acquired {
		t.Fatalf("owner lease: acquired=%t err=%v", acquired, err)
	}
	t.Cleanup(func() {
		if closeErr := lease.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	stoppeer.Publish(t, ctx, store, intent, startup, endpoint)
	return startup, reference, stops, contacts
}

func serveUpgradeInspectionPeer(t *testing.T, ctx context.Context, pin taskdir.RootPin, startup infrastartup.StartupReference, operation infraupgrade.UpgradeOperationID, action infraupgrade.UpgradeAction, stops, contacts *atomic.Int32) infrastartup.EndpointIdentity {
	t.Helper()
	path := filepath.Join(pin.Root(), "0000000000001")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	joined := make(chan struct{})
	t.Cleanup(func() {
		if closeErr := listener.Close(); closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
			t.Error(closeErr)
		}
		<-joined
	})
	go func() {
		defer close(joined)
		for {
			connection, acceptErr := listener.AcceptUnix()
			if errors.Is(acceptErr, net.ErrClosed) {
				return
			}
			if acceptErr != nil {
				t.Error(acceptErr)
				return
			}
			if replyErr := replyUpgradeInspection(ctx, connection, pin, startup, operation, action, stops, contacts); replyErr != nil {
				t.Error(replyErr)
			}
		}
	}()
	if err = os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	var socket unix.Stat_t
	if err = unix.Lstat(path, &socket); err != nil {
		t.Fatal(err)
	}
	return infrastartup.EndpointIdentity{Path: path, DirectoryDev: pin.Device(), DirectoryInode: pin.Inode(), SocketDev: uint64(socket.Dev), SocketInode: uint64(socket.Ino)}
}

// A finite wire double echoes the authenticated subject and bounded pending
// projection. Native mutation/phase behavior is not implemented by this peer.
func replyUpgradeInspection(ctx context.Context, connection *net.UnixConn, pin taskdir.RootPin, startup infrastartup.StartupReference, operation infraupgrade.UpgradeOperationID, action infraupgrade.UpgradeAction, stops, contacts *atomic.Int32) (resultErr error) {
	defer func() { resultErr = errors.Join(resultErr, connection.Close()) }()
	deadline, _ := ctx.Deadline()
	if err := connection.SetDeadline(deadline); err != nil {
		return err
	}
	var request map[string]json.RawMessage
	if err := json.NewDecoder(io.LimitReader(connection, controlrecord.MaxControlRecordSize)).Decode(&request); err != nil {
		return err
	}
	if _, stop := request["stop_protocol"]; stop {
		stops.Add(1)
		request["code"] = json.RawMessage(`"busy"`)
		return json.NewEncoder(connection).Encode(request)
	}
	var actual infraupgrade.UpgradeRequest
	if err := json.Unmarshal(request["request"], &actual); err != nil {
		return err
	}
	var err error
	if actual.Action == infraupgrade.UpgradeStatus {
		outcome := infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeOK, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}}
		request["outcome"], err = json.Marshal(outcome)
		if err != nil {
			return err
		}
		return json.NewEncoder(connection).Encode(request)
	}
	contacts.Add(1)
	if actual.OperationID != operation || actual.Action != action {
		return infraorigin.ErrIdentity
	}
	observed, _, err := upgradeview.Observe(ctx, pin, upgradestate.UpgradeOperationID(operation))
	if err != nil {
		return err
	}
	outcome := infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradePending, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}, ReasonCode: "inspection_edge_pending", Report: infraupgrade.UpgradeReport{OperationID: operation, Mode: infraupgrade.UpgradeMode(observed.Mode), Phase: infraupgrade.UpgradeMigrating, Predecessor: observed.Predecessor, Completed: true}}
	request["outcome"], err = json.Marshal(outcome)
	if err != nil {
		return err
	}
	return json.NewEncoder(connection).Encode(request)
}
