package authfixture

import (
	"errors"
	"net"
	"os"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerwire"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/sockets"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupfixture"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/testutil/socketfixture"
)

// This same-process socket fixture proves authentication component observations,
// not a separate resident, trusted native birth, or managed-image authority.
type Fixture struct {
	Root        string
	Store       *taskdir.Store
	Listener    *net.UnixListener
	Client      *net.UnixConn
	Server      *net.UnixConn
	Intent      infrastartup.StartupIntent
	Assumption  infrastartup.StartupAssumption
	Publication infrastartup.OwnerPublication
	Request     ownerframe.OwnerRequest
}

func New(t *testing.T) *Fixture {
	t.Helper()
	directory, err := socketfixture.Acquire(".oa-")
	if err != nil {
		t.Fatal(err)
	}
	root := directory.Path()
	fixture := &Fixture{Root: root}
	t.Cleanup(func() {
		closeErr := fixture.close()
		if closeErr != nil {
			t.Errorf("retained authentication fixture %s: %v", root, closeErr)
		}
		if removeErr := directory.Finish(closeErr == nil); removeErr != nil {
			t.Error(removeErr)
		}
	})
	fixture.Store, err = taskdir.InitStore(root)
	if err != nil {
		t.Fatal(err)
	}
	fixture.connect(t)
	fixture.records(t)
	return fixture
}

func (f *Fixture) connect(t *testing.T) {
	t.Helper()
	address := &net.UnixAddr{Name: infrastartup.OwnerEndpointPath(f.Root, 1), Net: "unix"}
	var err error
	f.Listener, err = net.ListenUnix("unix", address)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Listener.SetDeadline(time.Now().Add(hanglimit.Duration)); err != nil {
		t.Fatal(err)
	}
	f.Client, err = net.DialUnix("unix", nil, address)
	if err != nil {
		t.Fatal(err)
	}
	f.Server, err = f.Listener.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
}

func (f *Fixture) close() error {
	var result error
	for _, connection := range []*net.UnixConn{f.Client, f.Server} {
		if connection != nil {
			if err := connection.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
				result = errors.Join(result, err)
			}
		}
	}
	if f.Listener != nil {
		if err := f.Listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			result = errors.Join(result, err)
		}
	}
	if f.Store != nil {
		result = errors.Join(result, f.Store.Close())
	}
	return result
}

func (f *Fixture) records(t *testing.T) {
	t.Helper()
	pin, err := f.Store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	bootID, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	process, err := processwatch.ObserveProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	f.Intent = startupfixture.StartupIntentFixture(t)
	f.Intent.Inputs.Root, f.Intent.Inputs.RootID = pin.Root(), pin.RootID()
	f.Intent.Inputs.RootDevice, f.Intent.Inputs.RootInode = pin.Device(), pin.Inode()
	f.Intent.Inputs.BootID = bootID
	// A legitimate prior assumption remains authentic after its original deadline.
	now := time.Now().UTC()
	f.Intent.AcceptedAt = now.Add(-3 * time.Nanosecond).Format(time.RFC3339Nano)
	f.Intent.Deadline = now.Add(-time.Nanosecond).Format(time.RFC3339Nano)
	startupfixture.RefreshIntentDigest(t, &f.Intent)
	reference, err := infrastartup.ReferenceStartup(f.Intent)
	if err != nil {
		t.Fatal(err)
	}
	f.Assumption = infrastartup.StartupAssumption{Startup: reference, Process: infrastartup.ProcessIdentity{PID: process.PID(), StartToken: process.StartToken()}, UID: os.Geteuid(), AssumedAt: now.Add(-2 * time.Nanosecond).Format(time.RFC3339Nano)}
	socket, err := sockets.Observe(infrastartup.OwnerEndpointPath(f.Root, 1))
	if err != nil {
		t.Fatal(err)
	}
	f.Publication = infrastartup.OwnerPublication{Protocol: infraprotocol.RecordProtocolVersion, Startup: reference, Endpoint: infrastartup.EndpointIdentity{Path: infrastartup.OwnerEndpointPath(f.Root, 1), DirectoryDev: pin.Device(), DirectoryInode: pin.Inode(), SocketDev: uint64(socket.Dev), SocketInode: uint64(socket.Ino)}}
	f.Rebind(t)
	f.Request = ownerframe.OwnerRequest{Protocol: ownerwire.Protocol, RootID: pin.RootID(), Owner: reference, Client: f.Assumption.Process, Action: ownerframe.OwnerStatus, Deadline: now.Add(time.Minute).Format(time.RFC3339Nano)}
	digest, err := f.Publication.Digest(f.Intent, f.Assumption)
	if err != nil {
		t.Fatal(err)
	}
	f.Request.PublicationSHA256 = digest
}

func (f *Fixture) Rebind(t *testing.T) {
	t.Helper()
	startupfixture.RefreshIntentDigest(t, &f.Intent)
	reference, err := infrastartup.ReferenceStartup(f.Intent)
	if err != nil {
		t.Fatal(err)
	}
	f.Assumption.Startup, f.Publication.Startup = reference, reference
	digest, err := f.Assumption.Digest(f.Intent)
	if err != nil {
		t.Fatal(err)
	}
	f.Publication.AssumptionSHA256 = digest
	digest, err = f.Publication.Digest(f.Intent, f.Assumption)
	if err != nil {
		t.Fatal(err)
	}
	f.Request.Owner, f.Request.PublicationSHA256 = reference, digest
}
