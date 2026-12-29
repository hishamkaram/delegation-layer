package pueue

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/controlwire"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/managedconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/ownerpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/testutil/raceenv"
	"golang.org/x/sys/unix"
)

const qualifiedControlCallerMode = "--test-qualified-control-caller"

// This fixed caller invokes the production command and owner protocol. Native
// fault signals/descriptor observations remain in internal/lifetime tests.
func runQualifiedControlCaller(arguments []string) (resultErr error) {
	if len(arguments) != 6 {
		return errors.New("qualified control fixture requires six fixed arguments")
	}
	deadline, err := strconv.ParseInt(arguments[5], 10, 64)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Unix(0, deadline))
	defer cancel()
	root, binary, owner, role, helper := arguments[0], arguments[1], arguments[2], arguments[3], arguments[4]
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	files, err := qualifiedCallerLeases(base)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, privatepath.CloseFiles(files)) }()
	if err = qualifiedCallerConfig(base); err != nil {
		return err
	}
	ctx = WithControlLease(ctx, qualifiedFixtureLease{files: files})
	return WithBootstrapLockContext(ctx, root, func(locked context.Context) error {
		return runQualifiedControlCommand(locked, root, binary, owner, role, helper, time.Unix(0, deadline))
	})
}

type qualifiedFixtureLease struct{ files []*os.File }

func (l qualifiedFixtureLease) DuplicateControlLeaseFiles() ([]*os.File, error) {
	var result []*os.File
	for _, file := range l.files {
		duplicate, err := duplicateCloseOnExec(file, "qualified-control-fixture-lease")
		if err != nil {
			return nil, errors.Join(err, privatepath.CloseFiles(result))
		}
		result = append(result, duplicate)
	}
	return result, nil
}

func qualifiedCallerLeases(base string) (files []*os.File, resultErr error) {
	defer func() {
		if resultErr != nil {
			resultErr = errors.Join(resultErr, privatepath.CloseFiles(files))
			files = nil
		}
	}()
	for _, name := range []string{"queue", "task-maintenance", "lifetime", "instance"} {
		file, err := os.OpenFile(filepath.Join(base, name+".lock"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
		if err != nil {
			return files, err
		}
		files = append(files, file)
		if err = unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
			return files, err
		}
	}
	for _, fd := range []int{3, 4} {
		file := os.NewFile(uintptr(fd), "qualified-caller-ipc")
		if file == nil {
			return files, os.ErrInvalid
		}
		files = append(files, file)
		if err := markControlLeaseCloseOnExec(file); err != nil {
			return files, err
		}
	}
	return files, nil
}

func qualifiedCallerConfig(base string) error {
	if err := os.MkdirAll(filepath.Join(base, "data"), 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(base, "run"), 0o700); err != nil {
		return err
	}
	secret := os.Getenv("DELEGATE_MANAGED_SHUTDOWN_SECRET")
	if secret == "" {
		return errors.New("qualified native fixture secret missing")
	}
	if err := os.WriteFile(filepath.Join(base, "data", "shared_secret"), []byte(secret), 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(base, "pueue.yml"), []byte(managedconfig.YAML(base, filepath.Join(base, "s"))), 0o600)
}

func runQualifiedControlCommand(ctx context.Context, root, binary, owner, role, helper string, deadline time.Time) error {
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	options := Options{ControlOwnerExecutable: owner, ObservationTimeout: time.Second, Environment: raceenv.Prepare([]string{"HOME=" + root, "PATH=/usr/bin:/bin", "LANG=C"})}
	client, err := Bind(ctx, binary, filepath.Join(base, "pueue.yml"), options)
	if err != nil {
		return errors.Join(err, client.CloseAfterPending(err))
	}
	if role == "shutdown-migration" || role == "shutdown-recovered" {
		client, err = qualifiedCallerCanonicalLegacy(ctx, root, binary, role, client)
		if err != nil {
			return err
		}
	}
	started := make(chan error, 1)
	client.options.Observer = qualifiedCallerObserver(base, started)
	completed := make(chan error, 1)
	go func() {
		var commandErr error
		switch role {
		case "shutdown", "shutdown-migration", "shutdown-recovered":
			_, commandErr = client.ShutdownDispatched(ctx)
		case "status", "log", "edit":
			args := []string{role}
			if role == "log" || role == "edit" {
				args = append(args, "1")
			}
			_, commandErr = client.command(ctx, nil, args...)
		default:
			command := exec.Command(helper, "-test.run=^TestManagedShutdownLeaseFixture$", hanglimit.ChildTimeout)
			command.Dir = root
			command.Env = raceenv.Prepare([]string{"DELEGATE_MANAGED_SHUTDOWN_ROLE=1", "DELEGATE_MANAGED_SHUTDOWN_BASE=" + base, "DELEGATE_MANAGED_SHUTDOWN_SECRET=" + os.Getenv("DELEGATE_MANAGED_SHUTDOWN_SECRET"), "DELEGATE_MANAGED_SHUTDOWN_DEADLINE=" + strconv.FormatInt(deadline.UnixNano(), 10)})
			pending := startControlOwnedCapturedWithConsume(ctx, owner, command, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", client.options.Observer, "", nil, nil)
			_, commandErr = transport.AwaitPending(ctx, pending)
		}
		completed <- commandErr
	}()
	if err = waitQualifiedCallerStart(ctx, started, completed); err != nil {
		return err
	}
	if err = waitQualifiedCallerRelease(ctx, base); err != nil {
		return err
	}
	// Deliberate caller loss after native handoff: kernel close only, never
	// bootstrap LOCK_UN. The production managed owner retains its sole Wait.
	os.Exit(0)
	return nil
}

func waitQualifiedCallerStart(ctx context.Context, started, completed <-chan error) error {
	select {
	case err := <-started:
		if err != nil {
			return err
		}
	case err := <-completed:
		return errors.Join(errors.New("native command completed before primary Start observation"), err)
	case <-ctx.Done():
		return ctx.Err()
	}
	return nil
}

func qualifiedCallerCanonicalLegacy(ctx context.Context, root, binary, role string, client *Client) (*Client, error) {
	daemon := filepath.Join(filepath.Dir(binary), "pueued")
	if err := attachPrivateDaemon(client, daemon); err != nil {
		return nil, err
	}
	if role == "shutdown-migration" {
		return bindRecordedPredecessorTransport(ctx, root, client.Binding(), client.options)
	}
	saved := client.Binding()
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	if err := os.WriteFile(filepath.Join(base, "pueue.yml"), []byte(managedconfig.YAML(base, filepath.Join(base, "new.sock"))), 0o600); err != nil {
		return nil, err
	}
	current, err := Bind(ctx, binary, filepath.Join(base, "pueue.yml"), client.options)
	if err != nil {
		return nil, errors.Join(err, current.CloseAfterPending(err))
	}
	if err = attachPrivateDaemon(current, daemon); err != nil {
		return nil, errors.Join(err, current.CloseAfterPending(err))
	}
	return bindSavedEndpointMigration(ctx, saved, current)
}

func qualifiedCallerObserver(base string, started chan<- error) func(protocol.CommandEvent) {
	return func(event protocol.CommandEvent) {
		if event.Stage != "started" {
			return
		}
		ref, err := processwatch.ObserveProcess(event.PID)
		if err == nil {
			err = writeQualifiedFixtureRecord(filepath.Join(base, "cli.json"), qualifiedFixtureIdentity{PID: ref.PID(), Token: ref.StartToken()})
		}
		select {
		case started <- err:
		default:
		}
	}
}

type qualifiedFixtureIdentity struct {
	PID   int    `json:"pid"`
	Token string `json:"token"`
}

func writeQualifiedFixtureRecord(path string, record qualifiedFixtureIdentity) error {
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		return err
	}
	return recordfile.Publish(filepath.Dir(path), path, data)
}

func waitQualifiedCallerRelease(ctx context.Context, base string) error {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(filepath.Join(base, "abort")); err == nil {
			return errors.New("native fixture launches/observation aborted")
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if _, err := os.Stat(filepath.Join(base, "managed.release-caller")); err == nil {
			return nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func TestInheritedControlLeasesCloseOnExec(t *testing.T) {
	original, err := os.OpenFile(filepath.Join(t.TempDir(), "lease"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := original.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	raw, err := unix.FcntlInt(original.Fd(), unix.F_DUPFD, 128)
	if err != nil {
		t.Fatal(err)
	}
	var inherited []*os.File
	t.Cleanup(func() {
		if len(inherited) > 0 {
			if closeErr := privatepath.CloseFiles(inherited); closeErr != nil {
				t.Error(closeErr)
			}
		} else {
			if closeErr := unix.Close(raw); closeErr != nil && !errors.Is(closeErr, unix.EBADF) {
				t.Error(closeErr)
			}
		}
	})
	before, err := unix.FcntlInt(uintptr(raw), unix.F_GETFD, 0)
	if err != nil || before&unix.FD_CLOEXEC != 0 {
		t.Fatalf("fixture must start with non-CLOEXEC descriptor: flags=%d err=%v", before, err)
	}
	inherited, err = inheritedControlLeaseFiles(raw, 1)
	if err != nil {
		t.Fatal(err)
	}
	flags, err := unix.FcntlInt(inherited[0].Fd(), unix.F_GETFD, 0)
	if err != nil {
		t.Fatal(err)
	}
	if flags&unix.FD_CLOEXEC == 0 {
		t.Fatal("inherited lease remains non-CLOEXEC before reconstructed child Start")
	}
}

func TestInheritedControlLeaseFailureClosesEarlierDescriptors(t *testing.T) {
	original, err := os.OpenFile(filepath.Join(t.TempDir(), "lease"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := original.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	first, err := unix.FcntlInt(original.Fd(), unix.F_DUPFD, 128)
	if err != nil {
		t.Fatal(err)
	}
	second, err := unix.FcntlInt(original.Fd(), unix.F_DUPFD, first+1)
	if err != nil {
		t.Fatal(err)
	}
	if second != first+1 {
		t.Fatal("fixture descriptors are not contiguous")
	}
	if err = unix.Close(second); err != nil {
		t.Fatal(err)
	}
	files, err := inheritedControlLeaseFiles(first, 2)
	if err == nil {
		t.Fatal("closed inherited descriptor was accepted")
	}
	if len(files) != 0 {
		t.Fatal("failed inheritance returned unreachable partial ownership")
	}
	if _, inspectErr := unix.FcntlInt(uintptr(first), unix.F_GETFD, 0); !errors.Is(inspectErr, unix.EBADF) {
		t.Fatalf("earlier wrapped descriptor was not closed: %v", inspectErr)
	}
}

func newShutdownConstructionFixture(t *testing.T) (supervisorfixture.Paths, *Client) {
	t.Helper()
	return newRevocableShutdownFixture(t)
}

func TestPrivateShutdownRequiresCanonicalConstructionAndActualEX(t *testing.T) {
	fixture, canonical := newShutdownConstructionFixture(t)
	if _, err := canonical.privateShutdownContext(t.Context()); !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("construction alone granted shutdown forwarding: %v", err)
	}
	if err := withPublishedPrivateLockContext(t.Context(), fixture.StateRoot, "bootstrap.lock", unix.LOCK_SH, func(shared context.Context) error {
		if _, scopeErr := canonical.privateShutdownContext(shared); !errors.Is(scopeErr, protocol.ErrBinding) {
			t.Fatalf("SH granted EX classification: %v", scopeErr)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	plain, err := NewClient(canonical.Binding(), canonical.options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := plain.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	lookalike := newShutdownLookalike(t, fixture, canonical)
	if err = WithBootstrapLockContext(t.Context(), fixture.StateRoot, func(locked context.Context) error {
		if _, scopeErr := canonical.privateShutdownContext(locked); scopeErr != nil {
			return scopeErr
		}
		for name, client := range map[string]*Client{"saved identity only": plain, "staged-path lookalike": lookalike} {
			if _, scopeErr := client.privateShutdownContext(locked); !errors.Is(scopeErr, protocol.ErrBinding) {
				t.Fatalf("%s minted provenance: %v", name, scopeErr)
			}
		}
		changed := *canonical
		changed.runtimeBinding.Endpoint += "changed"
		if _, scopeErr := changed.privateShutdownContext(locked); !errors.Is(scopeErr, protocol.ErrBinding) {
			t.Fatalf("changed runtime retained construction authority: %v", scopeErr)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func newShutdownLookalike(t *testing.T, fixture supervisorfixture.Paths, canonical *Client) *Client {
	t.Helper()
	lookalikePath := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, ".migration-pueue-lookalike.yml")
	data, err := os.ReadFile(canonical.Binding().ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(lookalikePath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	lookalike, err := Bind(t.Context(), fixture.ClientPath, lookalikePath, Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := lookalike.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	lookalike.options.ControlOwnerExecutable = ownerpath.Executable(t)
	return lookalike
}

func TestPrivateShutdownSelectsTaggedBootstrapAmongMergedLeases(t *testing.T) {
	fixture, client := newShutdownConstructionFixture(t)
	decoyPath := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "decoy.lock")
	if err := os.WriteFile(decoyPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	err := withPublishedPrivateLockContext(t.Context(), fixture.StateRoot, "decoy.lock", unix.LOCK_EX, func(outer context.Context) error {
		return WithBootstrapLockContext(outer, fixture.StateRoot, func(locked context.Context) (resultErr error) {
			scoped, err := client.privateShutdownContext(locked)
			if err != nil {
				return err
			}
			duplicates, err := duplicateControlLeaseFiles(scoped)
			files := duplicates
			if err != nil {
				return err
			}
			defer func() { resultErr = errors.Join(resultErr, privatepath.CloseFiles(files)) }()
			record, err := privateShutdownForwarding(scoped, files)
			if err != nil {
				return err
			}
			if record == nil || record.LeaseIndex != 1 {
				t.Fatalf("selected first/merged lease instead of tagged EX: %+v", record)
			}
			assertShutdownSelectedDescriptor(t, record, files)
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
}

func assertShutdownSelectedDescriptor(t *testing.T, record *controlwire.Shutdown, files []*os.File) {
	t.Helper()
	selected, err := controlOwnerShutdownFiles(controlwire.Request{Shutdown: record}, files)
	if err != nil {
		t.Fatal(err)
	}
	if len(selected) != 1 || selected[0] != files[1] {
		t.Fatal("forwarding included a merged lease")
	}
	wrong := *record
	wrong.LeaseIndex = 0
	if _, selectErr := controlOwnerShutdownFiles(controlwire.Request{Shutdown: &wrong}, files); selectErr == nil {
		t.Fatal("decoy descriptor accepted as tagged bootstrap")
	}
	wrong = *record
	wrong.Bootstrap.Inode++
	if _, selectErr := controlOwnerShutdownFiles(controlwire.Request{Shutdown: &wrong}, files); !errors.Is(selectErr, protocol.ErrBinding) {
		t.Fatalf("changed descriptor identity accepted: %v", selectErr)
	}
}

func TestPrivateShutdownRejectsDifferentRootBootstrap(t *testing.T) {
	_, client := newShutdownConstructionFixture(t)
	other := supervisorfixture.New(t)
	if err := WithBootstrapLockContext(t.Context(), other.StateRoot, func(locked context.Context) error {
		if _, scopeErr := client.privateShutdownContext(locked); !errors.Is(scopeErr, protocol.ErrBinding) {
			t.Fatalf("other root bootstrap authorized shutdown: %v", scopeErr)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func nonIsolatedShutdownFixture(t *testing.T) (supervisorfixture.Paths, string) {
	t.Helper()
	fixture := supervisorfixture.New(t)
	resolution, err := pathcontext.Current()
	if err != nil {
		t.Fatal(err)
	}
	config, _, err := ensurePrivateConfigContext(t.Context(), fixture.StateRoot, resolution, allowPrivateGenerationForTest{}, supervisorfixture.InstalledCallback(t, fixture.StateRoot))
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(string(original), "show_confirmation_questions: false", "show_confirmation_questions: true", 1)
	if changed == string(original) {
		t.Fatal("fixture did not enable confirmation")
	}
	if err = os.WriteFile(config, []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	return fixture, config
}

func TestBindUnqualifiedPrivateConfigPreservesReadOnlyObservation(t *testing.T) {
	fixture, config := nonIsolatedShutdownFixture(t)
	client, bindErr := Bind(t.Context(), fixture.ClientPath, config, Options{})
	t.Cleanup(func() {
		if closeErr := client.CloseAfterPending(bindErr); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if bindErr != nil {
		t.Fatalf("parseable canonical config lost Bind compatibility: %v", bindErr)
	}
	if client.privateConstruction != nil {
		t.Fatal("nonisolated config acquired shutdown provenance")
	}
	if err := os.WriteFile(filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "ready"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Snapshot(t.Context()); err != nil {
		t.Fatalf("bound status observation changed: %v", err)
	}
	clone, err := client.WithObservationTimeout(DefaultObservationTimeout)
	if err != nil {
		t.Fatal(err)
	}
	clone.options.ControlOwnerExecutable = ownerpath.Executable(t)
	if err = WithBootstrapLockContext(t.Context(), fixture.StateRoot, func(locked context.Context) error {
		assertUnqualifiedShutdownRefused(t, locked, clone)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func assertUnqualifiedShutdownRefused(t *testing.T, ctx context.Context, client *Client) {
	t.Helper()
	entries := make(chan protocol.CommandEvent, 4)
	client.options.Observer = func(event protocol.CommandEvent) { entries <- event }
	dispatched, err := client.ShutdownDispatched(ctx)
	if dispatched || !errors.Is(err, protocol.ErrBinding) || !errors.Is(err, protocol.ErrConfiguration) || client.privateConstructionErr == nil || !errors.Is(err, client.privateConstructionErr) {
		t.Fatalf("unqualified shutdown dispatched/lost qualification cause: dispatched=%t err=%v", dispatched, err)
	}
	select {
	case event := <-entries:
		t.Fatalf("unqualified shutdown entered command executor: %+v", event)
	default:
	}
}

func TestRequiredPrivateShutdownConstructionRejectsNonIsolatedConfig(t *testing.T) {
	fixture, config := nonIsolatedShutdownFixture(t)
	client, bindErr := Bind(t.Context(), fixture.ClientPath, config, Options{})
	t.Cleanup(func() {
		if closeErr := client.CloseAfterPending(bindErr); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if bindErr != nil {
		t.Fatal(bindErr)
	}
	if err := recordPrivateClientConstruction(client, fixture.StateRoot); !errors.Is(err, protocol.ErrConfiguration) {
		t.Fatalf("required qualification ignored prior refusal: %v", err)
	}
	migration, err := bindRecordedPredecessorTransport(t.Context(), fixture.StateRoot, client.Binding(), client.options)
	if migration != nil || !errors.Is(err, protocol.ErrConfiguration) {
		t.Fatalf("required migration construction accepted nonisolated config: client=%v err=%v", migration != nil, err)
	}
}

func TestPublishedPrivateRecoveryClientPreservesShutdownConstruction(t *testing.T) {
	fixture := supervisorfixture.New(t)
	original := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	options := privateMigrationTestOptions(fixture.StateRoot, privateTestObservationTimeout)
	options.RuntimeClientExecutable = fixture.ClientPath
	options.ControlOwnerExecutable = ownerpath.Executable(t)
	client, pairErr, err := preparePublishedPrivatePair(t.Context(), original.Binding(), options)
	t.Cleanup(func() {
		if closeErr := client.CloseAfterPending(err); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err != nil || pairErr != nil {
		t.Fatalf("published pair preparation: pair=%v operation=%v", pairErr, err)
	}
	requireQualifiedPrivateShutdown(t, fixture.StateRoot, client)
}

func TestRecordedPrivateMigrationClientPreservesShutdownConstruction(t *testing.T) {
	fixture := supervisorfixture.New(t)
	original := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	options := privateMigrationTestOptions(fixture.StateRoot, privateTestObservationTimeout)
	options.ControlOwnerExecutable = ownerpath.Executable(t)
	var client *Client
	var prepareErr error
	t.Cleanup(func() {
		if closeErr := client.CloseAfterPending(prepareErr); closeErr != nil {
			t.Error(closeErr)
		}
	})
	err := WithBootstrapLockContext(t.Context(), fixture.StateRoot, func(ctx context.Context) error {
		client, prepareErr = PrepareRecordedPrivateMigrationWithLock(ctx, fixture.StateRoot, original.Binding(), options)
		return prepareErr
	})
	if err != nil {
		t.Fatal(err)
	}
	requireQualifiedPrivateShutdown(t, fixture.StateRoot, client)
}

func requireQualifiedPrivateShutdown(t *testing.T, root string, client *Client) {
	t.Helper()
	// The setup daemon is finite and its original owner joins its actual Wait.
	// The same client must refuse an unscoped shutdown and accept the real EX.
	if err := client.Shutdown(t.Context()); !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("qualified private client accepted shutdown without EX: %v", err)
	}
	err := WithBootstrapLockContext(t.Context(), root, func(ctx context.Context) error {
		return client.Shutdown(ctx)
	})
	if err != nil {
		t.Fatalf("canonical preparation lost supported shutdown: %v", err)
	}
}
