package stoppeer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"golang.org/x/sys/unix"
)

func New(t *testing.T, ctx context.Context, store *taskdir.Store, pin taskdir.RootPin, binding supervisorref.SupervisorRef) (infrastartup.StartupReference, *atomic.Int32) {
	t.Helper()
	selected := infralaunch.LaunchContext{Protocol: infraprotocol.RecordProtocolVersion, Root: store.Root, RootID: store.RootID, OS: runtime.GOOS, SupervisorExecutable: binding.ClientExecutable, ControlEnvironment: []string{}, MaintenanceEnvironment: []string{}}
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
	contacts := new(atomic.Int32)
	endpoint := Serve(t, ctx, pin, startup, contacts)
	lease, acquired, err := infrastructure.TryAcquireLease(ctx, filepath.Join(store.Root, ".infrastructure-owner.lock"))
	if err != nil || !acquired {
		t.Fatalf("fixture owner lease not acquired: acquired=%t err=%v", acquired, err)
	}
	t.Cleanup(func() {
		if closeErr := lease.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	Publish(t, ctx, store, intent, startup, endpoint)
	return startup, contacts
}

func Publish(t *testing.T, ctx context.Context, store *taskdir.Store, intent infrastartup.StartupIntent, startup infrastartup.StartupReference, endpoint infrastartup.EndpointIdentity) {
	t.Helper()
	control, err := store.OpenInfrastructureContext(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := control.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	self, err := processwatch.ObserveProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	assumption := infrastartup.StartupAssumption{Startup: startup, Process: infrastartup.ProcessIdentity{PID: self.PID(), StartToken: self.StartToken()}, UID: os.Geteuid(), AssumedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	digest, err := assumption.Digest(intent)
	if err != nil {
		t.Fatal(err)
	}
	publication := infrastartup.OwnerPublication{Protocol: infraprotocol.RecordProtocolVersion, Startup: startup, AssumptionSHA256: digest, Endpoint: endpoint}
	if err = publication.Validate(intent, assumption); err != nil {
		t.Fatal(err)
	}
	for name, record := range map[string]any{"intent-00000000000000000001.json": intent, "assumption-00000000000000000001.json": assumption, "publication-00000000000000000001.json": publication} {
		if _, err = control.PutContext(ctx, name, record); err != nil {
			t.Fatal(err)
		}
	}
}

func Serve(t *testing.T, ctx context.Context, pin taskdir.RootPin, startup infrastartup.StartupReference, contacts *atomic.Int32) infrastartup.EndpointIdentity {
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
			if handleErr := replyUpgradeStopBusy(ctx, connection, startup, pin.RootID(), contacts); handleErr != nil {
				t.Error(handleErr)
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

func replyUpgradeStopBusy(ctx context.Context, connection *net.UnixConn, startup infrastartup.StartupReference, rootID string, contacts *atomic.Int32) (resultErr error) {
	defer func() { resultErr = errors.Join(resultErr, connection.Close()) }()
	deadline, _ := ctx.Deadline()
	if err := connection.SetDeadline(deadline); err != nil {
		return err
	}
	var request struct {
		StopProtocol int                           `json:"stop_protocol"`
		RootID       string                        `json:"root_id"`
		Owner        infrastartup.StartupReference `json:"owner"`
		Publication  string                        `json:"publication_sha256"`
	}
	if err := json.NewDecoder(io.LimitReader(connection, controlrecord.MaxControlRecordSize)).Decode(&request); err != nil {
		return err
	}
	if request.StopProtocol != 1 || request.RootID != rootID || request.Owner != startup {
		return fmt.Errorf("unexpected retirement subject: %+v", request)
	}
	contacts.Add(1)
	return json.NewEncoder(connection).Encode(struct {
		StopProtocol int                           `json:"stop_protocol"`
		RootID       string                        `json:"root_id"`
		Owner        infrastartup.StartupReference `json:"owner"`
		Publication  string                        `json:"publication_sha256"`
		Code         string                        `json:"code"`
	}{1, rootID, startup, request.Publication, "busy"})
}

// Issue #215: a retained completion tail must not retire the owner that started
// the successor and holds its only Wait when refresh gains no helper. Otherwise
// a later serving resident adopts the daemon and restart custody is stranded.
