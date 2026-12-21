package pueue

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/commandlog"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/ownerpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"golang.org/x/sys/unix"
)

func TestControlOwnerValidatesInstalledRoleBeforeConsume(t *testing.T) {
	for _, name := range []string{"missing installed", "fixed historical copy", "digest historical copy"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			owner := filepath.Join(root, "missing-owner")
			if name == "fixed historical copy" {
				owner = filepath.Join(root, ".supervisor", "delegate-run")
			}
			if name == "digest historical copy" {
				owner = filepath.Join(root, ".supervisor", "delegate-run-"+strings.Repeat("a", 64))
			}
			command := exec.Command("/bin/sh", "-c", "exit 0")
			command.Dir, command.Env = root, []string{}
			consumed := false
			pending := startControlOwnedCapturedWithConsume(t.Context(), owner, command, strings.Repeat("b", 32), nil, "", func() error { consumed = true; return nil }, nil)
			result, complete := pending.Result()
			if !complete || result.Started || consumed {
				t.Fatalf("unavailable or historical owner consumed command: complete=%t started=%t consumed=%t err=%v", complete, result.Started, consumed, result.Err)
			}
			if name == "missing installed" && !errors.Is(result.Err, os.ErrNotExist) {
				t.Fatalf("installed metadata fault lost original cause: %v", result.Err)
			}
			if name != "missing installed" && !errors.Is(result.Err, protocol.ErrConfiguration) {
				t.Fatalf("historical owner did not refuse explicitly: %v", result.Err)
			}
		})
	}
}

// This extra owns no admission authority. It deterministically releases the
// actual resource after the canonical Add checks but before its duplication.
type admissionReleaseDuringDup struct {
	resource   *taskdir.LifetimeOwnerLease
	original   *os.File
	armed      bool
	started    bool
	duplicates []*os.File
}

func (l *admissionReleaseDuringDup) observe(event protocol.CommandEvent) {
	if len(event.Argv) < 5 || event.Argv[3] != "add" || event.Argv[4] != "--escape" {
		return
	}
	if event.Stage == "entry" {
		l.armed = true
	}
	if event.Stage == "started" {
		l.started = true
	}
}

func (l *admissionReleaseDuringDup) DuplicateControlLeaseFiles() ([]*os.File, error) {
	if !l.armed {
		return nil, nil
	}
	if l.resource != nil {
		if err := l.resource.Release(); err != nil {
			return nil, err
		}
	}
	duplicate, err := duplicateCloseOnExec(l.original, "consume-order-decoy")
	if err != nil {
		return nil, err
	}
	l.duplicates = append(l.duplicates, duplicate)
	return []*os.File{duplicate}, nil
}

func TestControlAdmissionReleasedDuringDupDoesNotConsumePermit(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	fixture, permit, _, launch := prepareStagedOrdinarySubmission(t, fake)
	resource := consumeTestLifetimeLease(t, fixture.store)
	original := consumeTestDecoy(t)
	interposer := &admissionReleaseDuringDup{resource: resource, original: original}
	ctx := WithControlLease(WithControlLease(t.Context(), interposer), resource)
	fake.client.options.ControlOwnerExecutable = ownerpath.Executable(t)
	fake.client.options.Observer = interposer.observe
	_, err := fake.client.SubmitStagedWithGate(ctx, permit, launch, noApplicationGate(), func(queueobservation.Observation) error { return nil })
	if !errors.Is(err, task.ErrPermitAlreadyUsed) || errors.Is(err, ErrSubmissionUncertain) {
		t.Errorf("released actual lease did not refuse before Add: %v", err)
	}
	if permit.IsConsumed() {
		t.Error("failed actual lease duplication spent the submission permit")
	}
	if interposer.started || len(stagedInvocations(t, fake, "add")) != 0 {
		t.Error("lease preparation failure started Add")
	}
	if len(interposer.duplicates) != 1 {
		t.Errorf("interposer did not reach exactly the Add duplication: %d", len(interposer.duplicates))
	}
	assertConsumeDuplicatesClosed(t, interposer.duplicates)
	// Close joins the command work owner, including the already-completed failed
	// Pending. The actual resource must also be free after its successful Release.
	if closeErr := fake.client.Close(); closeErr != nil {
		t.Error(closeErr)
	}
	control, openErr := fixture.store.OpenInfrastructureContext(t.Context(), true)
	if openErr != nil {
		t.Fatal(openErr)
	}
	candidate, acquireErr := control.TryAcquireLifetimeOwnerContext(t.Context())
	if closeErr := errors.Join(candidate.Release(), control.Close()); closeErr != nil {
		t.Error(closeErr)
	}
	if acquireErr != nil {
		t.Errorf("released lifetime resource still busy: %v", acquireErr)
	}
}

func TestControlOwnerConsumeFailureClosesPreparedResources(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	fixture := newTaskFixture(t, fake.client.Binding())
	resource := consumeTestLifetimeLease(t, fixture.store)
	interposer := &admissionReleaseDuringDup{original: consumeTestDecoy(t), armed: true}
	ctx := WithControlLease(WithControlLease(t.Context(), resource), interposer)
	fake.client.options.ControlOwnerExecutable = ownerpath.Executable(t)
	cause := errors.New("canonical consume refused")
	result, err := fake.client.command(ctx, func() error {
		if len(interposer.duplicates) != 1 {
			t.Error("consume ran before descriptor preparation")
		}
		return cause
	}, "status")
	if !errors.Is(err, cause) || result.Started {
		t.Errorf("consume refusal lost its cause or started a command: %+v err=%v", result, err)
	}
	if len(stagedInvocations(t, fake, "status")) != 0 {
		t.Error("consume refusal entered the CLI")
	}
	assertConsumeDuplicatesClosed(t, interposer.duplicates)
	if closeErr := fake.client.Close(); closeErr != nil {
		t.Error(closeErr)
	}
	control, openErr := fixture.store.OpenInfrastructureContext(t.Context(), true)
	if openErr != nil {
		t.Fatal(openErr)
	}
	candidate, acquireErr := control.TryAcquireLifetimeOwnerContext(t.Context())
	if closeErr := errors.Join(candidate.Release(), control.Close()); closeErr != nil {
		t.Error(closeErr)
	}
	if !errors.Is(acquireErr, task.ErrLockBusy) {
		t.Errorf("closing copies released caller's lifetime resource: %v", acquireErr)
	}
}

func consumeTestDecoy(t *testing.T) *os.File {
	t.Helper()
	original, err := os.OpenFile(filepath.Join(t.TempDir(), "decoy"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := original.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return original
}

func assertConsumeDuplicatesClosed(t *testing.T, descriptors []*os.File) {
	t.Helper()
	for _, descriptor := range descriptors {
		if _, err := unix.FcntlInt(descriptor.Fd(), unix.F_GETFD, 0); !errors.Is(err, unix.EBADF) {
			t.Errorf("prepared descriptor remains reachable: %v", err)
		}
	}
}

func consumeTestLifetimeLease(t *testing.T, store *taskdir.Store) *taskdir.LifetimeOwnerLease {
	t.Helper()
	control, err := store.OpenInfrastructureContext(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := control.AcquireLifetimeOwner(t.Context())
	t.Cleanup(func() {
		if closeErr := errors.Join(lease.Release(), control.Close()); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return lease
}

func TestControlOwnerManagedStagedSubmission(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	fixture := newTaskFixture(t, fake.client.Binding())
	ctx := t.Context()
	permit, err := fixture.taskDir.ReserveSubmissionContext(t.Context(), fake.client.Binding())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { releaseStagedSubmissionPermit(t, permit) })
	fake.client.options.ControlOwnerExecutable = ownerpath.Executable(t)
	if fake.client.privateConstruction != nil {
		t.Fatal("fixture must exercise an external bound supervisor")
	}
	launch := protocol.Launch{RunnerExecutable: fake.executable, RootPath: fixture.store.Root, Supervised: true}
	observation, err := fake.client.SubmitStagedWithGate(ctx, permit, launch, noApplicationGate(), func(candidate queueobservation.Observation) error {
		receipt, receiptErr := candidate.Receipt()
		if receiptErr != nil {
			return receiptErr
		}
		return fixture.taskDir.RecordSupervisorReceipt(*receipt)
	})
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := fixture.taskDir.ReadSupervisorReceipt()
	if err != nil || receipt == nil || receipt.NumericTaskID != observation.NumericTaskID {
		t.Fatalf("actual staged receipt missing: %+v err=%v", receipt, err)
	}
	if len(stagedInvocations(t, fake, "add")) != 1 || len(stagedInvocations(t, fake, "enqueue")) != 1 {
		t.Fatalf("staged protocol cardinality changed: %+v", commandlog.Read(t, fake.logPath))
	}
}

// Managed admission has only the staged entry, and that entry never adds a
// row whose receipt it has no way to commit.
func TestControlAdmissionManagedSubmissionRequiresACommit(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	_, permit, _, launch := prepareStagedOrdinarySubmission(t, fake)
	fake.client.options.ControlOwnerExecutable = ownerpath.Executable(t)
	before := len(commandlog.Read(t, fake.logPath))
	observation, err := fake.client.SubmitStagedWithGate(context.Background(), permit, launch, noApplicationGate(), nil)
	if !errors.Is(err, protocol.ErrConfiguration) || observation.Matched || permit.IsConsumed() {
		t.Fatalf("managed submission without a commit was admitted: observation=%+v consumed=%t err=%v", observation, permit.IsConsumed(), err)
	}
	if len(commandlog.Read(t, fake.logPath)) != before {
		t.Fatal("a submission without a commit started CLI work")
	}
}

func TestControlAdmissionClientViewsFollowImmutableClone(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	executable := ownerpath.Executable(t)
	client, err := NewClient(fake.client.Binding(), Options{ObservationTimeout: time.Second, ControlOwnerExecutable: executable})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	clone, err := client.WithObservationTimeout(2 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if client.options.ControlOwnerExecutable != executable || clone.options.ControlOwnerExecutable != executable || client.ControlTimeout() != PrivateControlTimeout(Options{ObservationTimeout: time.Second}) || clone.ControlTimeout() != PrivateControlTimeout(Options{ObservationTimeout: 2 * time.Second}) {
		t.Fatal("derived views lost selected owner/budget or changed original")
	}
	var absent *Client
	if absent.ControlTimeout() != 0 {
		t.Fatal("nil client claims a usable owner or budget")
	}
}

type admissionUncomparableLease []int

func (admissionUncomparableLease) DuplicateControlLeaseFiles() ([]*os.File, error) { return nil, nil }

func TestControlAdmissionGenericAttachmentRemainsUnchanged(t *testing.T) {
	generic := admissionUncomparableLease{1}
	ctx := WithControlLease(WithControlLease(t.Context(), generic), generic)
	if len(controlLeaseContextFrom(ctx).extra) != 2 {
		t.Fatal("generic attachment semantics changed")
	}
}
