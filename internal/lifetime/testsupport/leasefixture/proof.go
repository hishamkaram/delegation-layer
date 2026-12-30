//go:build linux || darwin

package leasefixture

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/scopepoll"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/descriptors"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/exitwatch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/fixturepath"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/leasechild"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/leasepeer"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/leasewire"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/placementobs"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/pueuefixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"golang.org/x/sys/unix"
)

type Host struct {
	Kill    leasechild.Kill
	Observe placementobs.Observe
}

// This test fixture owns native actors, exact direct-child Waits, descriptor
// copies and its pinned directory. It proves the bootstrap OFD mechanism, not
// production control-owner classification, daemon behavior or Stop authority.
type shutdownLeaseProof struct {
	host            Host
	directory       *fixturepath.Directory
	binary, role    string
	deadline        time.Time
	files           []*os.File
	generation      descriptors.FileID
	excluded        []descriptors.FileID
	status, control *os.File
	listener        *net.UnixListener
	connection      *net.UnixConn
	caller          *leasechild.Child
	refs            map[string]processidentity.ProcessRef
	watches         map[string]*exitwatch.Watch
}

func (host Host) Prove(t *testing.T) {
	if os.Getenv("DELEGATE_SHUTDOWN_LEASE_PROOF") != "1" {
		t.Skip("explicit native C3 proof; set DELEGATE_SHUTDOWN_LEASE_PROOF=1 and DELEGATE_SHUTDOWN_LEASE_PUEUE")
	}
	signalCtx, stopSignals := signal.NotifyContext(t.Context(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	ctx, cancel := context.WithTimeout(signalCtx, 150*time.Second)
	defer cancel()
	binary, err := pueuefixture.Verify(ctx, host.Kill.Run)
	if err != nil {
		t.Fatal(err)
	}
	if !t.Run("version-cancellation", host.testShutdownLeaseCancellation) {
		return
	}
	for _, role := range []string{"shutdown", "status", "log", "edit", "task-fixture", "provider-fixture", "editor-fixture", "pager-fixture"} {
		if !t.Run(role, func(t *testing.T) {
			proof := &shutdownLeaseProof{host: host, binary: binary, role: role, deadline: time.Now().Add(20 * time.Second), refs: make(map[string]processidentity.ProcessRef), watches: make(map[string]*exitwatch.Watch)}
			t.Cleanup(func() { proof.cleanup(ctx, t) })
			caseCtx, caseCancel := context.WithDeadline(ctx, proof.deadline)
			defer caseCancel()
			if runErr := proof.run(caseCtx, t); runErr != nil {
				t.Fatal(runErr)
			}
		}) {
			return
		}
	}
}

func (p *shutdownLeaseProof) run(ctx context.Context, t *testing.T) error {
	if err := p.prepare(ctx); err != nil {
		return err
	}
	if err := p.handoff(ctx); err != nil {
		return err
	}
	if gate := os.Getenv("DELEGATE_SHUTDOWN_LEASE_DRIVER_GATE"); gate != "" {
		return p.awaitDriverInterruption(ctx, gate)
	}
	if err := p.inspect(ctx, p.role == "shutdown"); err != nil {
		return err
	}
	if err := p.host.Kill(ctx, p.refs["owner"]); err != nil {
		return err
	}
	if err := p.watches["owner"].Wait(ctx); err != nil {
		return err
	}
	if err := processwatch.WaitProcessAbsent(ctx, p.refs["owner"]); err != nil {
		return err
	}
	if err := p.adopted(ctx); err != nil {
		return err
	}
	if err := p.ipcClosed(); err != nil {
		return err
	}
	if err := p.inspect(ctx, p.role == "shutdown"); err != nil {
		return err
	}
	expected := "acquired"
	if p.role == "shutdown" {
		expected = "busy"
	}
	if err := p.requireProbe(expected); err != nil {
		return err
	}
	if p.role != "shutdown" {
		t.Log("actual gated actor alive; bootstrap and excluded leases absent; IPC EOF/BrokenPipe proven")
		return nil
	}
	return p.finishShutdown(ctx, t)
}

func (p *shutdownLeaseProof) finishShutdown(ctx context.Context, t *testing.T) error {
	// Cached official 4.0.4 shutdown.rs sends exactly DaemonShutdown::Graceful
	// after authentication/version negotiation, then receives one response.
	if err := leasewire.WriteFrame(p.connection, []byte("0.31.1")); err != nil {
		return err
	}
	frame, err := leasewire.ReadFrame(p.connection)
	if err != nil {
		return err
	}
	if !bytes.Equal(frame, []byte("\xa1\x6eDaemonShutdown\x68Graceful")) {
		return errors.New("actual native CLI did not send exact Graceful CBOR")
	}
	if err = p.inspect(ctx, true); err != nil {
		return err
	}
	if err = p.requireProbe("busy"); err != nil {
		return err
	}
	if err = p.replacement(); err != nil {
		return err
	}
	if err = leasewire.WriteFrame(p.connection, []byte("\xa1\x67Success\x68complete")); err != nil {
		return err
	}
	if err = p.watches["cli"].Wait(ctx); err != nil {
		return err
	}
	if err = processwatch.WaitProcessAbsent(ctx, p.refs["cli"]); err != nil {
		return err
	}
	if err = p.requireProbe("acquired"); err != nil {
		return err
	}
	t.Log("actual pinned Rust CLI retained bootstrap OFD before/after exact Graceful send and caller exit/owner SIGKILL; fresh EX busy until native CLI exit; replaced inode refused; orphan Wait belongs to native adopter")
	return nil
}

func (p *shutdownLeaseProof) prepare(ctx context.Context) error {
	var err error
	p.directory, err = fixturepath.New()
	if err != nil {
		return err
	}
	if len(filepath.Join(p.directory.Path(), "s")) >= 104 {
		return errors.New("native fixture socket path exceeds portable UNIX geometry")
	}
	if err = p.writeConfig(); err != nil {
		return err
	}
	p.listener, err = net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(p.directory.Path(), "s"), Net: "unix"})
	if err != nil {
		return err
	}
	if err = p.listener.SetDeadline(p.deadline); err != nil {
		return err
	}
	transfers, err := p.prepareFiles(ctx)
	if err != nil {
		return err
	}
	command, err := leasewire.Command(p.directory.Path(), "caller", p.role, p.binary, p.deadline)
	if err != nil {
		return err
	}
	command.ExtraFiles = transfers
	p.caller, err = p.host.Kill.Start(command)
	closeErr := leasewire.CloseFiles(transfers)
	for _, file := range transfers {
		for index, owned := range p.files {
			if owned == file {
				p.files[index] = nil
			}
		}
	}
	return errors.Join(err, closeErr)
}

func (p *shutdownLeaseProof) prepareFiles(ctx context.Context) ([]*os.File, error) {
	var transfers []*os.File
	for _, name := range []string{"bootstrap", "queue", "task-maintenance", "lifetime", "instance"} {
		file, err := p.directory.OpenFile(name+".lock", os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
		if err != nil {
			return nil, err
		}
		p.files = append(p.files, file)
		transfers = append(transfers, file)
		if err = unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
			return nil, err
		}
		identity, identityErr := descriptors.Identity(file)
		if identityErr != nil {
			return nil, identityErr
		}
		if name == "bootstrap" {
			p.generation = identity
		} else {
			p.excluded = append(p.excluded, identity)
		}
	}
	observed, err := descriptors.Inspect(ctx, os.Getpid(), p.host.Kill.Run)
	if err != nil {
		return nil, err
	}
	for _, file := range transfers {
		identity, identityErr := descriptors.Identity(file)
		if identityErr != nil {
			return nil, identityErr
		}
		if observed[int(file.Fd())] != identity {
			return nil, errors.New("native descriptor observer cannot represent exact held regular lease identities")
		}
	}
	statusRead, statusWrite, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	p.status = statusRead
	p.files = append(p.files, statusRead, statusWrite)
	controlRead, controlWrite, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	p.control = controlWrite
	p.files = append(p.files, controlRead, controlWrite)
	return append(transfers, statusWrite, controlRead), nil
}

func (p *shutdownLeaseProof) writeConfig() error {
	type sharedConfig struct {
		UseUnixSocket bool   `json:"use_unix_socket"`
		Directory     string `json:"pueue_directory"`
		Runtime       string `json:"runtime_directory"`
		Socket        string `json:"unix_socket_path"`
		Secret        string `json:"shared_secret_path"`
		PID           string `json:"pid_path"`
		Aliases       string `json:"alias_file"`
		Cert          string `json:"daemon_cert"`
		Key           string `json:"daemon_key"`
	}
	root := p.directory.Path()
	shared := sharedConfig{UseUnixSocket: true, Directory: root, Runtime: root, Socket: filepath.Join(root, "s"), Secret: filepath.Join(root, "secret"), PID: filepath.Join(root, "daemon.pid"), Aliases: filepath.Join(root, "aliases"), Cert: filepath.Join(root, "cert"), Key: filepath.Join(root, "key")}
	data, err := json.Marshal(struct {
		Shared sharedConfig `json:"shared"`
	}{Shared: shared})
	if err != nil {
		return err
	}
	return errors.Join(p.directory.Write("config.json", data), p.directory.Write("secret", []byte(leasewire.Secret)))
}

func (p *shutdownLeaseProof) readRef(ctx context.Context, name string) (processidentity.ProcessRef, error) {
	if err := leasewire.WaitFile(ctx, p.directory.Path(), name+".json"); err != nil {
		return processidentity.ProcessRef{}, err
	}
	data, err := p.directory.ReadFile(name + ".json")
	if err != nil {
		return processidentity.ProcessRef{}, err
	}
	var identity leasewire.Identity
	if err = json.Unmarshal(data, &identity); err != nil {
		return processidentity.ProcessRef{}, err
	}
	return processidentity.NewProcessRef(identity.PID, identity.Token)
}

func (p *shutdownLeaseProof) handoff(ctx context.Context) error {
	for _, name := range []string{"owner", "cli"} {
		ref, err := p.readRef(ctx, name)
		if err != nil {
			return err
		}
		p.refs[name] = ref
		watch, watchErr := exitwatch.New(ref)
		if watchErr != nil {
			return fmt.Errorf("register %s exit: %w", name, watchErr)
		}
		p.watches[name] = watch
	}
	if err := p.caller.Wait(ctx); err != nil {
		return err
	}
	connection, err := p.listener.AcceptUnix()
	if err != nil {
		return err
	}
	p.connection = connection
	if err = connection.SetDeadline(p.deadline); err != nil {
		return err
	}
	frame, err := leasewire.ReadFrame(connection)
	if err != nil {
		return err
	}
	if string(frame) != leasewire.Secret {
		return errors.New("owned native protocol gate secret mismatch")
	}
	return leasepeer.Verify(connection, p.refs["cli"].PID())
}

func (p *shutdownLeaseProof) inspect(ctx context.Context, wantGeneration bool) error {
	ref := p.refs["cli"]
	if err := shutdownLeaseRequirePresent(ref); err != nil {
		return err
	}
	entries, err := descriptors.Inspect(ctx, ref.PID(), p.host.Kill.Run)
	if err != nil {
		return err
	}
	retained := false
	for _, identity := range entries {
		if identity == p.generation {
			retained = true
		}
		for _, excluded := range p.excluded {
			if identity == excluded {
				return errors.New("excluded queue/task/lifetime/instance lease leaked to actuator")
			}
		}
	}
	if retained != wantGeneration {
		return fmt.Errorf("actual actor bootstrap FD retention=%t, want %t", retained, wantGeneration)
	}
	return shutdownLeaseRequirePresent(ref)
}

func shutdownLeaseRequirePresent(ref processidentity.ProcessRef) error {
	present, err := processwatch.ProcessPresent(ref)
	if !present {
		return errors.Join(errors.New("exact gated actor is not live"), err)
	}
	return err
}

func (p *shutdownLeaseProof) adopted(ctx context.Context) error {
	return scopepoll.UntilEmpty(ctx, 10*time.Millisecond, func() (bool, error) {
		current, err := p.host.Observe(ctx, p.refs["cli"].PID(), "")
		if err != nil {
			return false, err
		}
		observed, err := processidentity.NewProcessRef(current.PID, current.StartToken)
		if err != nil {
			return false, err
		}
		same, err := processidentity.SameProcess(observed, p.refs["cli"])
		if !same {
			return false, errors.Join(errors.New("CLI identity changed during adoption"), err)
		}
		return current.Present && current.ParentPID != p.refs["owner"].PID(), err
	}, scopepoll.Sleep)
}

func (p *shutdownLeaseProof) ipcClosed() error {
	if err := shutdownLeaseRequirePresent(p.refs["cli"]); err != nil {
		return err
	}
	if err := p.status.SetReadDeadline(time.Now().Add(hanglimit.Duration)); err != nil {
		return err
	}
	var value [1]byte
	n, readErr := p.status.Read(value[:])
	if n != 0 || !errors.Is(readErr, io.EOF) {
		return errors.Join(errors.New("status writer survived owner death"), readErr)
	}
	_, writeErr := p.control.Write([]byte("p"))
	if !errors.Is(writeErr, syscall.EPIPE) {
		return errors.Join(errors.New("control reader survived owner death"), writeErr)
	}
	return shutdownLeaseRequirePresent(p.refs["cli"])
}

func (p *shutdownLeaseProof) requireProbe(expected string) (resultErr error) {
	path := filepath.Join(p.directory.Path(), "bootstrap.lock")
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), path)
	defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
	acquiredErr := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB)
	if acquiredErr != nil && !errors.Is(acquiredErr, unix.EWOULDBLOCK) {
		return acquiredErr
	}
	actual := "acquired"
	if acquiredErr != nil {
		actual = "busy"
	}
	descriptor, err := descriptors.Identity(file)
	if err != nil {
		return err
	}
	var named unix.Stat_t
	if err = unix.Lstat(path, &named); err != nil {
		return err
	}
	if descriptor != p.generation || descriptor != (descriptors.FileID{Device: uint64(named.Dev), Inode: named.Ino}) {
		actual = "identity_changed"
	}
	if actual != expected {
		return fmt.Errorf("fresh independent OFD=%s, want %s", actual, expected)
	}
	return nil
}

func (p *shutdownLeaseProof) replacement() error {
	if err := p.directory.Rename("bootstrap.lock", "bootstrap.old"); err != nil {
		return err
	}
	replacement, err := p.directory.OpenFile("bootstrap.lock", os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	if err = replacement.Close(); err != nil {
		return err
	}
	if err = p.requireProbe("identity_changed"); err != nil {
		return err
	}
	if err = p.directory.Remove("bootstrap.lock"); err != nil {
		return err
	}
	if err = p.directory.Rename("bootstrap.old", "bootstrap.lock"); err != nil {
		return err
	}
	return p.requireProbe("busy")
}

func (p *shutdownLeaseProof) cleanup(parent context.Context, t *testing.T) {
	t.Helper()
	if p.directory == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), hanglimit.Duration)
	defer cancel()
	closeErr := p.closeActors(ctx)
	closeErr = errors.Join(closeErr, leasewire.CloseFiles(p.files))
	for _, watch := range p.watches {
		closeErr = errors.Join(closeErr, watch.Close())
	}
	if closeErr != nil {
		t.Errorf("retained native C3 diagnostics %s: %v", p.directory.Path(), closeErr)
	}
	if err := p.directory.Finish(closeErr == nil); err != nil {
		t.Error(err)
	}
}

func (p *shutdownLeaseProof) closeActors(ctx context.Context) error {
	return p.closeActorGateAfter(func() error { return p.settleActors(ctx) })
}

// closeActorGateAfter owns the exit-triggering connection through settlement.
func (p *shutdownLeaseProof) closeActorGateAfter(settle func() error) (resultErr error) {
	defer func() {
		if p.connection != nil {
			if err := p.connection.Close(); err != nil {
				resultErr = errors.Join(resultErr, fmt.Errorf("close CLI exit gate: %w", err))
			}
		}
		if p.listener != nil {
			if err := p.listener.Close(); err != nil {
				resultErr = errors.Join(resultErr, fmt.Errorf("close CLI exit-gate listener: %w", err))
			}
		}
	}()
	return settle()
}

func (p *shutdownLeaseProof) settleActors(ctx context.Context) (resultErr error) {
	if p.directory.Opened() {
		if err := p.directory.Write("abort", []byte("no-more-launches\n")); err != nil {
			resultErr = fmt.Errorf("prevent further actor launches: %w", err)
		}
	}
	if p.control != nil {
		_, err := p.control.Write([]byte("q"))
		if err != nil && !errors.Is(err, syscall.EPIPE) {
			resultErr = errors.Join(resultErr, fmt.Errorf("request caller shutdown: %w", err))
		}
	}
	if p.caller == nil {
		return resultErr
	}
	if err := p.caller.Close(ctx); err != nil {
		resultErr = errors.Join(resultErr, fmt.Errorf("settle caller: %w", err))
	}
	for _, name := range []string{"owner", "cli"} {
		resultErr = errors.Join(resultErr, p.settleActor(ctx, name))
	}
	return resultErr
}

func (p *shutdownLeaseProof) settleActor(ctx context.Context, name string) (resultErr error) {
	ref, ok := p.refs[name]
	if !ok {
		var err error
		ref, err = p.readRef(ctx, name)
		if err != nil {
			return fmt.Errorf("read %s actor identity: %w", name, err)
		}
		p.refs[name] = ref
	}
	present, err := processwatch.ProcessPresent(ref)
	if err != nil {
		resultErr = fmt.Errorf("observe %s actor: %w", name, err)
	}
	if present {
		signalErr := p.host.Kill(ctx, ref)
		if signalErr != nil && !errors.Is(signalErr, syscall.ESRCH) {
			resultErr = errors.Join(resultErr, fmt.Errorf("signal %s actor: %w", name, signalErr))
		}
	}
	if err := processwatch.WaitProcessAbsent(ctx, ref); err != nil {
		resultErr = errors.Join(resultErr, fmt.Errorf("wait for %s actor absence: %w", name, err))
	}
	return resultErr
}

func (host Host) testShutdownLeaseCancellation(t *testing.T) {
	directory, err := fixturepath.New()
	var child *leasechild.Child
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
		defer cancel()
		var closeErr error
		if child != nil {
			closeErr = child.Close(ctx)
		}
		if closeErr != nil {
			t.Errorf("retained version cancellation fixture %s: %v", directory.Path(), closeErr)
		}
		if finishErr := directory.Finish(closeErr == nil); finishErr != nil {
			t.Error(finishErr)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	command, err := leasewire.Command(directory.Path(), "version-gate", "", "", time.Now().Add(20*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	child, err = host.Kill.Start(command)
	if err != nil {
		t.Fatal(err)
	}
	if err = leasewire.WaitFile(ctx, directory.Path(), "version.json"); err != nil {
		t.Fatal(err)
	}
	cancel()
	settleErr := leasechild.Settle(ctx, child)
	if !errors.Is(settleErr, context.Canceled) {
		t.Fatalf("canceled version executor error=%v", settleErr)
	}
	select {
	case <-child.Done():
	default:
		t.Fatal("canceled version executor returned without exact child Wait")
	}
	cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), hanglimit.Duration)
	defer cleanupCancel()
	if err = processwatch.WaitProcessAbsent(cleanupCtx, child.Reference()); err != nil {
		t.Fatal(err)
	}
}
