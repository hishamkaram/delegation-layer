package operation

import (
	"errors"
	"os"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
	cpremoval "github.com/hishamkaram/delegation-layer/internal/workspace/operation/internal/checkpoint"
)

func TestCheckpointRemovalRegistrationAppendsContiguousAttempts(t *testing.T) {
	store := journaltest.NewCheckpointStore(t)
	original := openCheckpointOperation(t, store, journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('1'), time.Now().Add(time.Hour)))
	first := openCheckpointOperation(t, store, journaltest.RemovalRequest(store, journaltest.ID('2'), original))
	second := openCheckpointOperation(t, store, journaltest.RemovalRequest(store, journaltest.ID('3'), original))

	attempt, created, err := original.RegisterCheckpointRemoval(t.Context(), first, 0)
	want := removalAttemptForTest(first, 1)
	if err != nil || !created || attempt != want {
		t.Fatalf("first registration=%+v created=%t err=%v", attempt, created, err)
	}
	assertCheckpointRecordBytes(t, store, original, cpremoval.AttemptName(1), want)
	if attempt, created, err = original.RegisterCheckpointRemoval(t.Context(), first, 0); err != nil || created || attempt != want {
		t.Fatalf("registration replay=%+v created=%t err=%v", attempt, created, err)
	}
	if _, _, err = original.RegisterCheckpointRemoval(t.Context(), second, 0); !errors.Is(err, ErrCheckpointRemovalHeadChanged) || !errors.Is(err, os.ErrExist) {
		t.Fatalf("stale-head registration error=%v", err)
	}
	if attempt, created, err = original.RegisterCheckpointRemoval(t.Context(), second, 1); err != nil || !created || attempt != removalAttemptForTest(second, 2) {
		t.Fatalf("second registration=%+v created=%t err=%v", attempt, created, err)
	}
	attempts, err := original.CheckpointRemovalAttempts(t.Context())
	if err != nil || !slices.Equal(attempts, []checkpointcontract.CheckpointRemovalReference{want, removalAttemptForTest(second, 2)}) {
		t.Fatalf("attempts=%+v err=%v", attempts, err)
	}
}

func TestCheckpointRemovalRegistrationRefusesUnboundRequests(t *testing.T) {
	store := journaltest.NewCheckpointStore(t)
	deadline := time.Now().Add(time.Hour)
	original := openCheckpointOperation(t, store, journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('1'), deadline))
	other := openCheckpointOperation(t, store, journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('2'), deadline))
	wrongDigest := journaltest.RemovalRequest(store, journaltest.ID('3'), original)
	wrongDigest.Subject.SHA256 = journaltest.SHA('7')
	wrongCheckpoint := journaltest.RemovalRequest(store, journaltest.ID('4'), other)
	verify := journaltest.CheckpointBaseRequest(store, journaltest.ID('5'), contract.OperationVerify, deadline)
	verify.WorkspaceID, verify.Arguments, verify.Subject = journaltest.ID('6'), []string{"/bin/true"}, journaltest.RemovalRequest(store, journaltest.ID('5'), original).Subject
	for name, request := range map[string]contract.OperationRequest{"creation digest": wrongDigest, "checkpoint": wrongCheckpoint, "kind": verify} {
		removal := openCheckpointOperation(t, store, request)
		if _, _, err := original.RegisterCheckpointRemoval(t.Context(), removal, 0); !errors.Is(err, taskfault.ErrIdentityMismatch) {
			t.Fatalf("%s: unbound registration error=%v", name, err)
		}
	}
	if _, _, err := original.RegisterCheckpointRemoval(t.Context(), nil, 0); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("missing removal error=%v", err)
	}
	removal := openCheckpointOperation(t, store, journaltest.RemovalRequest(store, journaltest.ID('7'), original))
	if _, _, err := removal.RegisterCheckpointRemoval(t.Context(), removal, 0); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("removal registered on a removal journal: %v", err)
	}
	if attempts, err := original.CheckpointRemovalAttempts(t.Context()); err != nil || len(attempts) != 0 {
		t.Fatalf("refused registrations left attempts=%+v err=%v", attempts, err)
	}
}

// TestCheckpointRemovalConcurrentRegistrationHasOneWinner races removal
// requests through independent handles of the original journal. The shared
// operation lock admits exactly one reference at the observed head; every
// loser is refused and observes the canonical winner.
func TestCheckpointRemovalConcurrentRegistrationHasOneWinner(t *testing.T) {
	store := journaltest.NewCheckpointStore(t)
	request := journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('1'), time.Now().Add(time.Hour))
	original := openCheckpointOperation(t, store, request)
	const contenders = 6
	removals := make([]*Operation, contenders)
	handles := make([]*Operation, contenders)
	for index := range contenders {
		removals[index] = openCheckpointOperation(t, store, journaltest.RemovalRequest(store, journaltest.ID(byte('7'+index)), original))
		handle, err := LoadOperation(t.Context(), store, request.OperationID)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { closeOperation(t, handle) })
		handles[index] = handle
	}
	start := make(chan struct{})
	errs := make([]error, contenders)
	created := make([]bool, contenders)
	var wait sync.WaitGroup
	for index := range contenders {
		wait.Go(func() {
			<-start
			_, created[index], errs[index] = handles[index].RegisterCheckpointRemoval(t.Context(), removals[index], 0)
		})
	}
	close(start)
	wait.Wait()
	winner := -1
	for index := range contenders {
		switch {
		case errs[index] == nil && created[index] && winner < 0:
			winner = index
		case !errors.Is(errs[index], ErrCheckpointRemovalHeadChanged):
			t.Fatalf("contender %d created=%t err=%v", index, created[index], errs[index])
		}
	}
	attempts, err := original.CheckpointRemovalAttempts(t.Context())
	if winner < 0 || err != nil || !slices.Equal(attempts, []checkpointcontract.CheckpointRemovalReference{removalAttemptForTest(removals[winner], 1)}) {
		t.Fatalf("winner=%d attempts=%+v err=%v", winner, attempts, err)
	}
}

func TestCheckpointRemovalAmbiguousRegistrationReplaysSameRecord(t *testing.T) {
	store := journaltest.NewCheckpointStore(t)
	original := openCheckpointOperation(t, store, journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('1'), time.Now().Add(time.Hour)))
	removal := openCheckpointOperation(t, store, journaltest.RemovalRequest(store, journaltest.ID('2'), original))
	fault := &postLinkBarrierFault{name: cpremoval.AttemptName(1)}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	if _, _, err := original.RegisterCheckpointRemoval(t.Context(), removal, 0); !errors.Is(err, prooferr.ErrUncertainDurability) || !fault.fired {
		t.Fatalf("ambiguous registration error=%v fired=%t", err, fault.fired)
	}
	want := removalAttemptForTest(removal, 1)
	attempt, created, err := original.RegisterCheckpointRemoval(t.Context(), removal, 0)
	if err != nil || created || attempt != want {
		t.Fatalf("recovered registration=%+v created=%t err=%v", attempt, created, err)
	}
	later := openCheckpointOperation(t, store, journaltest.RemovalRequest(store, journaltest.ID('3'), original))
	if _, _, err = original.RegisterCheckpointRemoval(t.Context(), later, 0); !errors.Is(err, ErrCheckpointRemovalHeadChanged) {
		t.Fatalf("registration over a recovered head error=%v", err)
	}
}

func TestCheckpointRemovalInventoryRefusesCorruptAttempts(t *testing.T) {
	for name, seed := range corruptRemovalInventories() {
		t.Run(name, func(t *testing.T) {
			store := journaltest.NewCheckpointStore(t)
			original := openCheckpointOperation(t, store, journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('1'), time.Now().Add(time.Hour)))
			removal := openCheckpointOperation(t, store, journaltest.RemovalRequest(store, journaltest.ID('2'), original))
			seed(t, original, removal)
			if _, err := original.CheckpointRemovalAttempts(t.Context()); !errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("corrupt inventory read error=%v", err)
			}
			later := openCheckpointOperation(t, store, journaltest.RemovalRequest(store, journaltest.ID('3'), original))
			if _, _, err := original.RegisterCheckpointRemoval(t.Context(), later, 1); !errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("registration over corrupt inventory error=%v", err)
			}
		})
	}
}

// corruptRemovalInventories seeds raw removal-namespace records that no
// registration can produce: gaps, noncanonical or overflowing names, foreign
// families, unregistered receipts and invalid attempt lists.
func corruptRemovalInventories() map[string]func(*testing.T, *Operation, *Operation) {
	return map[string]func(*testing.T, *Operation, *Operation){
		"gap": func(t *testing.T, original, removal *Operation) {
			seedRemovalRecord(t, original, cpremoval.AttemptName(2), removalAttemptForTest(removal, 2))
		},
		"unpadded name": func(t *testing.T, original, removal *Operation) {
			seedRemovalRecord(t, original, "removal-attempt-1.json", removalAttemptForTest(removal, 1))
		},
		"overflowing name": func(t *testing.T, original, removal *Operation) {
			seedRemovalRecord(t, original, "removal-attempt-18446744073709551616.json", removalAttemptForTest(removal, 1))
		},
		"maximum sequence": func(t *testing.T, original, removal *Operation) {
			seedRemovalRecord(t, original, "removal-attempt-18446744073709551615.json", removalAttemptForTest(removal, ^uint64(0)))
		},
		"unknown family": func(t *testing.T, original, removal *Operation) {
			seedRemovalRecord(t, original, "removal-current.json", removalAttemptForTest(removal, 1))
		},
		"orphan receipt": func(t *testing.T, original, removal *Operation) {
			seedRemovalRecord(t, original, cpremoval.ReceiptName(1), removalReceiptForTest(removal, 1, checkpointcontract.CheckpointNothingToRemove))
		},
		"sequence mismatch": func(t *testing.T, original, removal *Operation) {
			seedRemovalRecord(t, original, cpremoval.AttemptName(1), removalAttemptForTest(removal, 2))
		},
		"foreign checkpoint": func(t *testing.T, original, removal *Operation) {
			attempt := removalAttemptForTest(removal, 1)
			attempt.CheckpointID = journaltest.ID('9')
			seedRemovalRecord(t, original, cpremoval.AttemptName(1), attempt)
		},
		"duplicate operation": func(t *testing.T, original, removal *Operation) {
			seedRemovalRecord(t, original, cpremoval.AttemptName(1), removalAttemptForTest(removal, 1))
			seedRemovalRecord(t, original, cpremoval.AttemptName(2), removalAttemptForTest(removal, 2))
		},
	}
}

func TestCheckpointRemovalReceiptsAuthenticateRegisteredAttempts(t *testing.T) {
	store := journaltest.NewCheckpointStore(t)
	original := openCheckpointOperation(t, store, journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('1'), time.Now().Add(time.Hour)))
	registered := openCheckpointOperation(t, store, journaltest.RemovalRequest(store, journaltest.ID('2'), original))
	unregistered := openCheckpointOperation(t, store, journaltest.RemovalRequest(store, journaltest.ID('3'), original))
	if _, _, err := original.RegisterCheckpointRemoval(t.Context(), registered, 0); err != nil {
		t.Fatal(err)
	}
	forged := removalReceiptForTest(unregistered, 1, checkpointcontract.CheckpointNothingToRemove)
	if err := original.RecordCheckpointRemovalReceipt(t.Context(), unregistered, forged); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("unregistered receipt error=%v", err)
	}
	wrongDigest := removalReceiptForTest(registered, 1, checkpointcontract.CheckpointNothingToRemove)
	wrongDigest.Attempt.RequestSHA256 = journaltest.SHA('7')
	if err := original.RecordCheckpointRemovalReceipt(t.Context(), registered, wrongDigest); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("wrong-digest receipt error=%v", err)
	}
	if err := original.RecordCheckpointRemovalReceipt(t.Context(), unregistered, removalReceiptForTest(registered, 1, checkpointcontract.CheckpointNothingToRemove)); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("receipt through another removal error=%v", err)
	}
	if _, err := original.CheckpointRemovalReceipt(t.Context(), forged.Attempt); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("unregistered receipt read error=%v", err)
	}
	if _, err := original.CheckpointRemovalReceipt(t.Context(), removalAttemptForTest(registered, 1)); !task.RecordAbsent(err) {
		t.Fatalf("unclosed attempt receipt error=%v, want absent", err)
	}
}

// TestCheckpointRemovalFailedAttemptDoesNotBlockLaterSuccess runs after the
// original lifetime is closed: registration and receipts need no launch
// permission, a failed attempt occupies only its own sequence, and the
// original result is never written.
func TestCheckpointRemovalFailedAttemptDoesNotBlockLaterSuccess(t *testing.T) {
	store := journaltest.NewCheckpointStore(t)
	original := openCheckpointOperation(t, store, journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('1'), time.Now().Add(-time.Second)))
	if err := original.RecordCheckpointCandidate(t.Context(), journaltest.CheckpointCandidate(t, original)); err != nil {
		t.Fatal(err)
	}
	if _, err := original.SealLifetimeUnlaunchedContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	first := openCheckpointOperation(t, store, journaltest.RemovalRequest(store, journaltest.ID('2'), original))
	second := openCheckpointOperation(t, store, journaltest.RemovalRequest(store, journaltest.ID('3'), original))
	if _, _, err := original.RegisterCheckpointRemoval(t.Context(), first, 0); err != nil {
		t.Fatal(err)
	}
	failed := removalReceiptForTest(first, 1, checkpointcontract.CheckpointUnavailable)
	failed.ReasonCode = checkpointcontract.CheckpointRemovalFailed
	recordRemovalReceipt(t, original, first, failed)
	if _, _, err := original.RegisterCheckpointRemoval(t.Context(), second, 1); err != nil {
		t.Fatalf("fresh attempt after a closed failure refused: %v", err)
	}
	removed := removalReceiptForTest(second, 2, checkpointcontract.CheckpointRemoved)
	recordRemovalReceipt(t, original, second, removed)
	assertCheckpointRecordBytes(t, store, original, cpremoval.ReceiptName(2), removed)
	retried := removalReceiptForTest(first, 1, checkpointcontract.CheckpointRemoved)
	if err := original.RecordCheckpointRemovalReceipt(t.Context(), first, retried); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("failed attempt receipt was replaced: %v", err)
	}
	if _, err := original.Result(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("removal wrote the original result: %v", err)
	}
}

func TestCheckpointRemovalWithoutCandidateCannotRecordRemoved(t *testing.T) {
	store := journaltest.NewCheckpointStore(t)
	original := openCheckpointOperation(t, store, journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('1'), time.Now().Add(time.Hour)))
	removal := openCheckpointOperation(t, store, journaltest.RemovalRequest(store, journaltest.ID('2'), original))
	if _, _, err := original.RegisterCheckpointRemoval(t.Context(), removal, 0); err != nil {
		t.Fatal(err)
	}
	removed := removalReceiptForTest(removal, 1, checkpointcontract.CheckpointRemoved)
	if err := original.RecordCheckpointRemovalReceipt(t.Context(), removal, removed); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("removed without candidate error=%v", err)
	}
	if _, err := original.control.PutContext(t.Context(), cpremoval.ReceiptName(1), removed); err != nil {
		t.Fatal(err)
	}
	if _, err := original.CheckpointRemovalReceipt(t.Context(), removed.Attempt); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("stored removed without candidate error=%v", err)
	}

	clean := openCheckpointOperation(t, store, journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('3'), time.Now().Add(time.Hour)))
	cleanRemoval := openCheckpointOperation(t, store, journaltest.RemovalRequest(store, journaltest.ID('4'), clean))
	if _, _, err := clean.RegisterCheckpointRemoval(t.Context(), cleanRemoval, 0); err != nil {
		t.Fatal(err)
	}
	recordRemovalReceipt(t, clean, cleanRemoval, removalReceiptForTest(cleanRemoval, 1, checkpointcontract.CheckpointNothingToRemove))
}

func recordRemovalReceipt(t *testing.T, original, removal *Operation, receipt checkpointcontract.CheckpointRemovalReceipt) {
	t.Helper()
	if err := original.RecordCheckpointRemovalReceipt(t.Context(), removal, receipt); err != nil {
		t.Fatal(err)
	}
	if err := original.RecordCheckpointRemovalReceipt(t.Context(), removal, receipt); err != nil {
		t.Fatalf("matching removal receipt replay failed: %v", err)
	}
	if stored, err := original.CheckpointRemovalReceipt(t.Context(), receipt.Attempt); err != nil || !reflect.DeepEqual(stored, receipt) {
		t.Fatalf("stored removal receipt=%+v err=%v", stored, err)
	}
}

func removalAttemptForTest(removal *Operation, sequence uint64) checkpointcontract.CheckpointRemovalReference {
	request := removal.Request()
	return checkpointcontract.CheckpointRemovalReference{
		SchemaVersion: task.SchemaVersion, CheckpointID: request.Subject.ID, Sequence: sequence, OperationID: request.OperationID, RequestSHA256: removal.Digest(),
	}
}

func removalReceiptForTest(removal *Operation, sequence uint64, status string) checkpointcontract.CheckpointRemovalReceipt {
	return checkpointcontract.CheckpointRemovalReceipt{
		SchemaVersion: task.SchemaVersion, Attempt: removalAttemptForTest(removal, sequence), Status: status,
		TerminationSHA256: journaltest.SHA('1'), WorkerWaitSHA256: journaltest.SHA('2'),
	}
}

func seedRemovalRecord[Record any](t *testing.T, original *Operation, name string, record Record) {
	t.Helper()
	if _, err := original.control.PutContext(t.Context(), name, record); err != nil {
		t.Fatal(err)
	}
}
