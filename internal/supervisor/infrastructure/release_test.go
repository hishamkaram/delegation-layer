package infrastructure

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/instancefile"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	startupsettlement "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/settlement"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupfixture"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// This fixture describes a released serving role while the actual observed
// incarnation is still this test process. It creates no daemon or native child.
func TestServingReleasedSettlementAllowsLiveWaiterHistory(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	j := f.entry.journal
	intent := f.entry.operation.Intent()
	reference := startupfixture.SettlementReference(t, intent)
	evidence, _, err := j.readSettlementEvidence(t.Context(), reference)
	if err != nil {
		t.Fatal(err)
	}
	record := startupsettlement.Record{Protocol: infraprotocol.RecordProtocolVersion, Startup: reference, ObservedBootID: j.bootID, SettledAt: time.Now().UTC().Format(time.RFC3339Nano), Reason: startupsettlement.Reason("serving-released")}
	if err = evidence.Bind(&record); err != nil {
		t.Fatal(err)
	}
	if err = record.Validate(intent); err != nil {
		t.Fatalf("released serving role rejected live waiter evidence: %v", err)
	}
	if err = j.withLeaseTransaction(t.Context(), f.entry.lease, func(tx *taskdir.ControlTransaction) error {
		_, putErr := tx.Put(recordpath.SettlementName(reference.Sequence), record)
		return putErr
	}); err != nil {
		t.Fatal(err)
	}
	replay, created, err := j.settleStartup(t.Context(), f.entry.lease, reference)
	if err != nil || created || replay != record {
		t.Fatalf("live waiter changed durable serving release: created=%t error=%v", created, err)
	}
	if err = j.reobserveSettlement(t.Context(), reference, j.bootID); err != nil {
		t.Fatalf("prior released serving history treated waiter as active owner: %v", err)
	}
}

func drainedServingReleaseFixture(t *testing.T) *ownerServerFixture {
	t.Helper()
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	if err := f.server.stopAcceptAndDrain(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-f.server.drained:
		f.server = nil
	default:
		t.Fatal("serving fixture did not drain")
	}
	return f
}

func TestServingReleaseRevokesGrantAndPermitsSuccessorElection(t *testing.T) {
	f := drainedServingReleaseFixture(t)
	original := f.entry.operation.Intent()
	selected := f.birthContext(t)
	grant := f.entry.grant
	released, err := f.entry.releaseServingContext(t.Context())
	if err != nil || !released {
		t.Fatalf("serving release: released=%t error=%v", released, err)
	}
	starts := 0
	if err = grant.GuardDaemonStart(t.Context(), f.root, func() error { starts++; return nil }); !errors.Is(err, os.ErrClosed) || starts != 0 {
		t.Fatalf("retired grant admitted a native Start: starts=%d error=%v", starts, err)
	}
	store, err := taskdir.OpenStore(f.root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	refusal := errors.New("refuse before actual native Start")
	host := &producerTestHost{artifacts: original.Inputs.Artifacts}
	request := EstablishmentRequest{Context: selected, Deadline: time.Now().Add(time.Minute)}
	attempt, err := producerInvocation(t).establishOutside(t.Context(), store, request, host, producerNative{start: func(*exec.Cmd) error { starts++; return refusal }})
	ownProducerAttempt(t, attempt)
	if !errors.Is(err, refusal) || attempt == nil || starts != 1 || host.calls != 1 {
		t.Fatalf("released live waiter prevented successor election: starts=%d prepares=%d error=%v", starts, host.calls, err)
	}
	if attempt.intent.Sequence != original.Sequence+1 {
		t.Fatal("successor reused retired startup sequence")
	}
	if err = attempt.requireSettledHistory(t.Context(), attempt.intent.Sequence); err != nil {
		t.Fatalf("new history rejected live retired incarnation: %v", err)
	}
}

func TestServingReleaseProtectedDirectoryRetainsLease(t *testing.T) {
	f := drainedServingReleaseFixture(t)
	directory := filepath.Join(f.root, "infrastructure")
	if err := os.Chmod(directory, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Chmod(directory, 0o700); err != nil {
			t.Error(err)
		}
	}()
	released, err := f.entry.releaseServingContext(t.Context())
	if released || !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("unsafe record directory granted serving release: released=%t error=%v", released, err)
	}
	if _, statErr := os.Stat(filepath.Join(directory, recordpath.SettlementName(1))); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("failed fence became release evidence: %v", statErr)
	}
	lease, acquired, leaseErr := TryAcquireLease(t.Context(), filepath.Join(f.root, instancefile.Name))
	if lease != nil {
		defer func() {
			if closeErr := lease.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		}()
	}
	if leaseErr != nil || acquired {
		t.Fatalf("unsafe record directory released serving lease: acquired=%t error=%v", acquired, leaseErr)
	}
}

type servingReleaseWriteFault struct {
	faultfixture.BaseFaultInjector
	cause error
	calls int
}

func (f *servingReleaseWriteFault) OnStageWrite(destination string, data []byte) (int, error) {
	if filepath.Base(destination) == recordpath.SettlementName(1) {
		f.calls++
		return 0, f.cause
	}
	return len(data), nil
}

func TestServingReleaseWriteFailureReportsFaultWithoutClaimingRetirement(t *testing.T) {
	f := drainedServingReleaseFixture(t)
	fault := &servingReleaseWriteFault{cause: errors.New("serving-release persistence interrupted")}
	store := f.entry.store
	store.SetFaultInjector(fault)
	defer store.SetFaultInjector(nil)
	released, err := f.entry.releaseServingContext(t.Context())
	if !released || !errors.Is(err, fault.cause) || fault.calls != 1 {
		t.Fatalf("actual retirement Put failure lost: released=%t writes=%d error=%v", released, fault.calls, err)
	}
	if _, statErr := os.Stat(filepath.Join(f.root, "infrastructure", recordpath.SettlementName(1))); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("failed Put fabricated release evidence: %v", statErr)
	}
	lease, acquired, leaseErr := TryAcquireLease(t.Context(), filepath.Join(f.root, instancefile.Name))
	if lease != nil {
		defer func() {
			if closeErr := lease.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		}()
	}
	if leaseErr != nil || !acquired {
		t.Fatalf("actual Put failure kept serving custody: acquired=%t error=%v", acquired, leaseErr)
	}
}

func TestServingReleaseWithoutOutstandingWaitClosesWithoutFence(t *testing.T) {
	f, waits := newDrainedResidentFixture(t)
	if err := finishResidentRuntime(t.Context(), f.entry, waits, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(f.root, "infrastructure", recordpath.SettlementName(1))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("normal process exit invented a serving-release record: %v", err)
	}
}

func TestServingReleaseInvalidSettlementRetainsLeaseAfterEndpointCloses(t *testing.T) {
	f := drainedServingReleaseFixture(t)
	path := filepath.Join(f.root, "infrastructure", recordpath.SettlementName(1))
	if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	released, err := f.entry.releaseServingContext(t.Context())
	if released || err == nil {
		t.Fatalf("invalid existing evidence released serving custody: released=%t error=%v", released, err)
	}
	if f.entry.endpoint != nil || !f.entry.closed {
		t.Fatal("test did not reach the revoked, endpoint-closed record phase")
	}
	lease, acquired, leaseErr := TryAcquireLease(t.Context(), filepath.Join(f.root, instancefile.Name))
	if lease != nil {
		defer func() {
			if closeErr := lease.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		}()
	}
	if leaseErr != nil || acquired {
		t.Fatalf("record precondition fault lost actual lease: acquired=%t error=%v", acquired, leaseErr)
	}
	data, readErr := os.ReadFile(path)
	if readErr != nil || string(data) != "{}\n" {
		t.Fatalf("precondition failure rewrote evidence: data=%q error=%v", data, readErr)
	}
}

// servingReleaseProofFault fails the infrastructure journal's proof barrier
// for the first `failures` calls, or every call when failures is negative.
type servingReleaseProofFault struct {
	faultfixture.BaseFaultInjector
	directory string
	failures  int
	calls     int
}

func (f *servingReleaseProofFault) OnDirBarrier(path string) error {
	if path != f.directory || f.failures == 0 {
		return nil
	}
	f.calls++
	if f.failures > 0 {
		f.failures--
	}
	return errors.New("injected serving-release proof failure")
}

func requireServingLeaseHeld(t *testing.T, root string) {
	t.Helper()
	lease, acquired, err := TryAcquireLease(t.Context(), filepath.Join(root, instancefile.Name))
	if lease != nil {
		defer func() {
			if closeErr := lease.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		}()
	}
	if err != nil || acquired {
		t.Fatalf("failed evidence proof released serving lease: acquired=%t error=%v", acquired, err)
	}
}

// A failed proof of the evidence read before the release write is not the
// Put failure that permits unfenced release, whether the transaction's
// later proof succeeds (one-shot) or also fails (persistent). The fault is
// armed only for the record phase, after grants and endpoint are revoked.
func TestServingReleaseEvidenceProofFailureRetainsLease(t *testing.T) {
	for _, tc := range []struct {
		name     string
		failures int
	}{{"one-shot", 1}, {"persistent", -1}} {
		t.Run(tc.name, func(t *testing.T) {
			f := drainedServingReleaseFixture(t)
			e := f.entry
			e.mu.Lock()
			e.closed = true
			if err := e.endpoint.closeContext(t.Context()); err != nil {
				e.mu.Unlock()
				t.Fatal(err)
			}
			e.endpoint = nil
			directory := filepath.Join(f.root, "infrastructure")
			fault := &servingReleaseProofFault{directory: directory, failures: tc.failures}
			e.store.SetFaultInjector(fault)
			canRelease, err := e.recordServingRelease(t.Context())
			e.store.SetFaultInjector(nil)
			e.mu.Unlock()
			if canRelease || !errors.Is(err, prooferr.ErrUncertainDurability) || fault.calls == 0 {
				t.Fatalf("unproven evidence permitted serving release: release=%t proofs=%d error=%v", canRelease, fault.calls, err)
			}
			if _, statErr := os.Stat(filepath.Join(directory, recordpath.SettlementName(1))); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("unproven evidence wrote a serving release: %v", statErr)
			}
			requireServingLeaseHeld(t, f.root)

			released, err := e.releaseServingContext(t.Context())
			if err != nil || !released {
				t.Fatalf("serving release after the proof: released=%t error=%v", released, err)
			}
			if _, statErr := os.Stat(filepath.Join(directory, recordpath.SettlementName(1))); statErr != nil {
				t.Fatalf("proven serving release left no settlement: %v", statErr)
			}
		})
	}
}

// An existing settlement that names another publication is an identity
// verdict read from the journal. A crash could still remove that record, so
// the verdict stands only over a proven journal: with the final proof failed
// the caller sees uncertain durability alone, never the identity class.
func TestSettlementIdentityVerdictIsWithheldOverAFailedProof(t *testing.T) {
	for _, tc := range []struct {
		name     string
		failures int
	}{{"failed proof", -1}, {"proven", 0}} {
		t.Run(tc.name, func(t *testing.T) {
			f, reference := contradictingSettlementFixture(t)
			j := f.entry.journal
			fault := &servingReleaseProofFault{directory: filepath.Join(f.root, "infrastructure"), failures: tc.failures}
			f.entry.store.SetFaultInjector(fault)
			_, created, err := j.settleStartup(t.Context(), f.entry.lease, reference)
			f.entry.store.SetFaultInjector(nil)
			if created {
				t.Fatal("a contradicting settlement was replaced")
			}
			if tc.failures != 0 {
				if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, infraorigin.ErrIdentity) || errors.Is(err, task.ErrEvidenceFault) || fault.calls == 0 {
					t.Fatalf("identity verdict over a failed proof = %v after %d proofs; want uncertain durability alone", err, fault.calls)
				}
				return
			}
			if !prooferr.DecisionIs(err, infraorigin.ErrIdentity) {
				t.Fatalf("identity verdict over a proven journal = %v; want the identity class", err)
			}
		})
	}
}

// contradictingSettlementFixture publishes a serving-released settlement
// bound to the attempt's evidence except for a different publication digest.
func contradictingSettlementFixture(t *testing.T) (*ownerServerFixture, infrastartup.StartupReference) {
	t.Helper()
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	j := f.entry.journal
	reference := startupfixture.SettlementReference(t, f.entry.operation.Intent())
	evidence, _, err := j.readSettlementEvidence(t.Context(), reference)
	if err != nil {
		t.Fatal(err)
	}
	record := startupsettlement.Record{Protocol: infraprotocol.RecordProtocolVersion, Startup: reference, ObservedBootID: j.bootID, SettledAt: time.Now().UTC().Format(time.RFC3339Nano), Reason: startupsettlement.ServingReleased}
	if err = evidence.Bind(&record); err != nil {
		t.Fatal(err)
	}
	record.PublicationSHA256 = strings.Repeat("0", 64)
	if err = j.withLeaseTransaction(t.Context(), f.entry.lease, func(tx *taskdir.ControlTransaction) error {
		_, putErr := tx.Put(recordpath.SettlementName(reference.Sequence), record)
		return putErr
	}); err != nil {
		t.Fatal(err)
	}
	return f, reference
}

func TestServingReleasePutBoundaryPreservesIndependentCleanupFailures(t *testing.T) {
	putFailure := &servingReleasePutError{cause: syscall.EIO}
	otherPut := &servingReleasePutError{cause: syscall.EIO}
	for _, test := range []struct {
		name string
		err  error
		want bool
	}{
		{"actual Put", putFailure, true},
		{"wrapped actual Put", fmt.Errorf("transaction: %w", putFailure), true},
		{"joined actual Put", errors.Join(putFailure), true},
		{"same errno from cleanup", errors.Join(putFailure, syscall.EIO), false},
		{"different cleanup fault", errors.Join(putFailure, syscall.EBADF), false},
		{"wrapped joined same errno", fmt.Errorf("transaction: %w", errors.Join(putFailure, syscall.EIO)), false},
		{"different Put boundary", otherPut, false},
		{"different Put boundary wrapping original", &servingReleasePutError{cause: putFailure}, false},
		{"untagged same errno", syscall.EIO, false},
		{"absent error", nil, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := onlyServingReleasePutFailure(test.err, putFailure); got != test.want {
				t.Fatalf("release permission=%t want=%t for %v", got, test.want, test.err)
			}
		})
	}
	if !errors.Is(putFailure, syscall.EIO) {
		t.Fatal("Put provenance boundary hid its original cause")
	}
}
