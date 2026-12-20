package taskdir

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/executionclosure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/cancelpoint"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/closurememo"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/launchinventory"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimefault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
)

// memoTask returns a task whose canonical lifetime closure has the given kind.
func memoTask(t *testing.T, kind lifetimeclosure.LifetimeClosureKind) (*Store, *TaskDir) {
	t.Helper()
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	recordHandoffLifetime(t, td, kind)
	return store, td
}

// sameClosureObservation compares proof and pending reason, and requires
// neither observation to carry a memo record failure.
func sameClosureObservation(got, want executionclosure.ConnectorExecutionClosureObservation) bool {
	return got.MemoRecordFailure == nil && want.MemoRecordFailure == nil &&
		reflect.DeepEqual(got.Proof, want.Proof) && got.PendingReason == want.PendingReason
}

func memoPath(td *TaskDir) string {
	return filepath.Join(td.Dir, lifetimepath.Directory, closurememo.Name)
}

func requireMemoAbsent(t *testing.T, td *TaskDir) {
	t.Helper()
	if _, err := os.Lstat(memoPath(td)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("closure memo exists: %v", err)
	}
}

// Every monotonic lifetime kind is recorded by the maintenance owner, and the
// recorded memo then reproduces exactly the canonical proof without running
// the canonical verification (whose barrier is made to fail).
func TestClosureMemoReproducesCanonicalProofForEveryLifetimeKind(t *testing.T) {
	kinds := map[lifetimeclosure.LifetimeClosureKind]executionclosure.ConnectorClosureKind{
		lifetimeclosure.LifetimeClosureRegisteredNative:      executionclosure.ConnectorClosureRegisteredNative,
		lifetimeclosure.LifetimeClosureRegisteredRecovered:   executionclosure.ConnectorClosureRegisteredRecovered,
		lifetimeclosure.LifetimeClosureLegacyPreviousBoot:    executionclosure.ConnectorClosureLegacyPreviousBoot,
		lifetimeclosure.LifetimeClosureUnregisteredRecovered: executionclosure.ConnectorClosureUnregisteredRecovered,
	}
	for lifetimeKind, want := range kinds {
		t.Run(string(want), func(t *testing.T) {
			store, td := memoTask(t, lifetimeKind)
			passive, err := store.ReadTaskExecutionClosureContext(t.Context(), td.TaskID)
			testassert.Must(t, err)
			if passive.Proof == nil || passive.Proof.Kind != want {
				t.Fatalf("canonical proof = %+v, want kind %s", passive, want)
			}
			requireMemoAbsent(t, td)
			recorded, err := store.ProveTaskExecutionClosureContext(t.Context(), td.TaskID)
			testassert.Must(t, err)
			if !sameClosureObservation(recorded, passive) {
				t.Fatalf("recording proof = %+v, want %+v", recorded, passive)
			}
			if _, err = os.Lstat(memoPath(td)); err != nil {
				t.Fatalf("maintenance owner did not record memo: %v", err)
			}
			store.SetFaultInjector(&connectorVerificationFailure{failure: errors.New("canonical verification ran")})
			warm, err := store.ProveTaskExecutionClosureContext(t.Context(), td.TaskID)
			testassert.Must(t, err)
			if !sameClosureObservation(warm, passive) {
				t.Fatalf("memo proof = %+v, want %+v", warm, passive)
			}
		})
	}
}

func TestClosureMemoPassiveObservationWritesNothing(t *testing.T) {
	store, td := memoTask(t, lifetimeclosure.LifetimeClosureRegisteredNative)
	before := testfiles.Snapshot(t, store.Root)
	observed, err := store.ReadTaskExecutionClosureContext(t.Context(), td.TaskID)
	testassert.Must(t, err)
	if observed.Proof == nil {
		t.Fatalf("closed task was not proven: %+v", observed)
	}
	if !reflect.DeepEqual(before, testfiles.Snapshot(t, store.Root)) {
		t.Fatal("passive closure observation changed the state root")
	}
}

func TestClosureMemoIsNotRecordedWithoutLifetimeClosure(t *testing.T) {
	store, td := memoTask(t, lifetimeclosure.LifetimeClosureOpen)
	observed, err := store.ProveTaskExecutionClosureContext(t.Context(), td.TaskID)
	testassert.Must(t, err)
	if observed.Proof != nil {
		t.Fatalf("open lifetime yielded closure: %+v", observed)
	}
	requireMemoAbsent(t, td)
}

// recordedMemoTask returns a registered-native task with a recorded memo.
func recordedMemoTask(t *testing.T) (*Store, *TaskDir, []byte) {
	t.Helper()
	store, td := memoTask(t, lifetimeclosure.LifetimeClosureRegisteredNative)
	_, err := store.ProveTaskExecutionClosureContext(t.Context(), td.TaskID)
	testassert.Must(t, err)
	memo, err := os.ReadFile(memoPath(td))
	testassert.Must(t, err)
	return store, td, memo
}

// A memo never stands in for evidence it no longer matches: every mismatch
// reaches the canonical verification, made observable here by failing its
// barrier, and the memo is left as it was.
func TestClosureMemoMismatchDefersToCanonicalRefusal(t *testing.T) {
	for name, damage := range map[string]func(t *testing.T, td *TaskDir){
		"deleted registration": func(t *testing.T, td *TaskDir) {
			testassert.Must(t, os.Remove(filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.RegistrationName)))
		},
		"changed termination": func(t *testing.T, td *TaskDir) {
			path := filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.TerminationName)
			data, err := os.ReadFile(path)
			testassert.Must(t, err)
			testassert.Must(t, os.WriteFile(path, append(data[:len(data)-1:len(data)-1], ' ', '}'), 0o600))
		},
		"extra launch": func(t *testing.T, td *TaskDir) {
			testassert.Must(t, os.WriteFile(filepath.Join(td.Dir, lifetimepath.Directory, launchinventory.TaskName(7)), []byte("{}"), 0o600))
		},
		"unexpected lifetime entry": func(t *testing.T, td *TaskDir) {
			testassert.Must(t, os.WriteFile(filepath.Join(td.Dir, lifetimepath.Directory, "unexpected.json"), []byte("{}"), 0o600))
		},
		"bound absence filled": func(t *testing.T, td *TaskDir) {
			testassert.Must(t, os.WriteFile(filepath.Join(td.Dir, "provider.start"), []byte("{}"), 0o600))
		},
	} {
		t.Run(name, func(t *testing.T) {
			store, td, memo := recordedMemoTask(t)
			damage(t, td)
			// Only the proving entry issues the barrier that makes the
			// canonical verification observable.
			store.SetFaultInjector(&connectorVerificationFailure{failure: errors.New("canonical verification ran")})
			observed, err := store.ProveTaskExecutionClosureContext(t.Context(), td.TaskID)
			if err == nil || observed.Proof != nil {
				t.Fatalf("mismatched memo was trusted: %+v %v", observed, err)
			}
			after, readErr := os.ReadFile(memoPath(td))
			testassert.Must(t, readErr)
			if !reflect.DeepEqual(after, memo) {
				t.Fatal("mismatched memo was rewritten")
			}
		})
	}
}

// Valid evidence added after the memo changes the closure; the canonical
// proof decides it and the existing memo is neither trusted nor replaced.
func TestClosureMemoValidAdditionUsesCanonicalProof(t *testing.T) {
	store, td := memoTask(t, lifetimeclosure.LifetimeClosureLegacyPreviousBoot)
	_, err := store.ProveTaskExecutionClosureContext(t.Context(), td.TaskID)
	testassert.Must(t, err)
	memo, err := os.ReadFile(memoPath(td))
	testassert.Must(t, err)
	recordHandoffPreviousBootAbsence(t, td)
	observed, err := store.ProveTaskExecutionClosureContext(t.Context(), td.TaskID)
	testassert.Must(t, err)
	if observed.Proof == nil || observed.Proof.Kind != executionclosure.ConnectorClosureRegisteredRecovered {
		t.Fatalf("valid added completion was not proven canonically: %+v", observed)
	}
	after, err := os.ReadFile(memoPath(td))
	testassert.Must(t, err)
	if !reflect.DeepEqual(after, memo) {
		t.Fatal("existing memo was replaced")
	}
}

func TestClosureMemoInvalidMemoFailsClosed(t *testing.T) {
	for name, corrupt := range map[string]func(t *testing.T, path string){
		"malformed":   func(t *testing.T, path string) { testassert.Must(t, os.WriteFile(path, []byte("{"), 0o600)) },
		"unsafe mode": func(t *testing.T, path string) { testassert.Must(t, os.Chmod(path, 0o644)) },
		"unbound request": func(t *testing.T, path string) {
			rewriteMemo(t, path, func(memo *closurememo.Memo) {
				memo.Records = slices.DeleteFunc(memo.Records, func(record closurememo.Record) bool { return record.Name == "task.json" })
			})
		},
		"unbound lifetime record": func(t *testing.T, path string) {
			rewriteMemo(t, path, func(memo *closurememo.Memo) {
				memo.Records = slices.DeleteFunc(memo.Records, func(record closurememo.Record) bool {
					return record.Name == filepath.Join(lifetimepath.Directory, lifetimepath.RegistrationName)
				})
			})
		},
		"other task": func(t *testing.T, path string) {
			data, err := os.ReadFile(path)
			testassert.Must(t, err)
			var memo closurememo.Memo
			testassert.Must(t, controlrecord.DecodeStrict(data, &memo))
			memo.TaskID = "ffffffffffffffffffffffffffffffff"
			rewritten, err := controlrecord.MarshalCanonical(memo)
			testassert.Must(t, err)
			testassert.Must(t, os.WriteFile(path, rewritten, 0o600))
		},
	} {
		t.Run(name, func(t *testing.T) {
			store, td, _ := recordedMemoTask(t)
			corrupt(t, memoPath(td))
			observed, err := store.ReadTaskExecutionClosureContext(t.Context(), td.TaskID)
			if err == nil || observed.Proof != nil {
				t.Fatalf("invalid memo did not fail closed: %+v %v", observed, err)
			}
		})
	}
}

func TestClosureMemoKeepsTaskExclusions(t *testing.T) {
	store, td, _ := recordedMemoTask(t)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, owner.Release()) })
	observed, err := store.ReadTaskExecutionClosureContext(t.Context(), td.TaskID)
	testassert.Must(t, err)
	if observed.Proof != nil || observed.PendingReason != executionclosure.ConnectorClosureOwnerBusy {
		t.Fatalf("memo bypassed busy lifetime owner: %+v", observed)
	}
}

// Recording is acceleration only: an entry a memo cannot bind, or a failed
// memo write, never turns the owner's proven closure into a fault.
func TestClosureMemoRecordingNeverReplacesProvenClosure(t *testing.T) {
	for name, fixture := range map[string]struct {
		prepare  func(t *testing.T, store *Store, td *TaskDir)
		reported bool
	}{
		"unclassified lifetime entry": {func(t *testing.T, _ *Store, td *TaskDir) {
			testassert.Must(t, os.WriteFile(filepath.Join(td.Dir, lifetimepath.Directory, ".DS_Store"), []byte("x"), 0o600))
		}, false},
		"memo link failure": {func(_ *testing.T, store *Store, _ *TaskDir) {
			store.SetFaultInjector(&closureMemoWriteFailure{at: "link"})
		}, true},
		"memo stage write failure": {func(_ *testing.T, store *Store, _ *TaskDir) {
			store.SetFaultInjector(&closureMemoWriteFailure{at: "write"})
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			store, td := memoTask(t, lifetimeclosure.LifetimeClosureRegisteredNative)
			passive, err := store.ReadTaskExecutionClosureContext(t.Context(), td.TaskID)
			testassert.Must(t, err)
			fixture.prepare(t, store, td)
			recorded, err := store.ProveTaskExecutionClosureContext(t.Context(), td.TaskID)
			if err != nil || !reflect.DeepEqual(recorded.Proof, passive.Proof) || recorded.PendingReason != passive.PendingReason {
				t.Fatalf("owner proof = %+v %v, want %+v", recorded, err, passive)
			}
			if (recorded.MemoRecordFailure != nil) != fixture.reported {
				t.Fatalf("memo record failure = %v, want reported %t", recorded.MemoRecordFailure, fixture.reported)
			}
			requireMemoAbsent(t, td)
			requireNoLifetimeStage(t, td)
		})
	}
}

// A memo whose directory barrier failed after linking holds the proven bytes;
// the proof stands, the stage is removed and the memo is then used.
func TestClosureMemoUncertainDurabilityKeepsProofWithoutStage(t *testing.T) {
	store, td := memoTask(t, lifetimeclosure.LifetimeClosureRegisteredNative)
	store.SetFaultInjector(&closureMemoWriteFailure{at: "post-link"})
	recorded, err := store.ProveTaskExecutionClosureContext(t.Context(), td.TaskID)
	if err != nil || recorded.Proof == nil || !errors.Is(recorded.MemoRecordFailure, prooferr.ErrUncertainDurability) {
		t.Fatalf("uncertain memo durability replaced proof or went unreported: %+v %v", recorded, err)
	}
	requireNoLifetimeStage(t, td)
	store.SetFaultInjector(&connectorVerificationFailure{failure: errors.New("canonical verification ran")})
	warm, err := store.ProveTaskExecutionClosureContext(t.Context(), td.TaskID)
	if err != nil || !reflect.DeepEqual(warm.Proof, recorded.Proof) {
		t.Fatalf("linked memo was not used: %+v %v", warm, err)
	}
}

func requireNoLifetimeStage(t *testing.T, td *TaskDir) {
	t.Helper()
	stages, err := filepath.Glob(filepath.Join(td.Dir, lifetimepath.Directory, "stage.*.tmp"))
	testassert.Must(t, err)
	if len(stages) != 0 {
		t.Fatalf("failed memo write left stages: %v", stages)
	}
}

var errClosureMemoStageRetained = errors.New("fixture memo stage retained")

type closureMemoWriteFailure struct {
	faultfixture.BaseFaultInjector
	at        string
	keepStage bool
	onFailure func()
	memoStage string
}

func (f *closureMemoWriteFailure) OnCleanupUnlink(stage string) error {
	if f.keepStage && stage == f.memoStage {
		return errClosureMemoStageRetained
	}
	return nil
}

func (f *closureMemoWriteFailure) OnStageWrite(destination string, data []byte) (int, error) {
	if f.at == "write" && filepath.Base(destination) == closurememo.Name {
		return 0, errors.New("fixture memo stage write failure")
	}
	return len(data), nil
}

func (f *closureMemoWriteFailure) OnLink(stage, destination string) error {
	if f.at == "link" && filepath.Base(destination) == closurememo.Name {
		f.memoStage = stage
		if f.onFailure != nil {
			f.onFailure()
		}
		return errors.New("fixture memo link failure")
	}
	return nil
}

func (f *closureMemoWriteFailure) OnPostLinkDirBarrier(destination string) error {
	if f.at == "post-link" && filepath.Base(destination) == closurememo.Name {
		return errors.New("fixture memo directory barrier failure")
	}
	return nil
}

// Each schema version owns its own memo name: another version's memo is
// neither evidence nor an invalid memo, so upgrades and downgrades keep
// proving canonically and record their own version.
func TestClosureMemoIgnoresOtherSchemaVersions(t *testing.T) {
	store, td := memoTask(t, lifetimeclosure.LifetimeClosureRegisteredNative)
	other := filepath.Join(td.Dir, lifetimepath.Directory, "closure-verified.v1.json")
	testassert.Must(t, os.WriteFile(other, []byte("{\"schema_version\":1}"), 0o600))
	observed, err := store.ProveTaskExecutionClosureContext(t.Context(), td.TaskID)
	if err != nil || observed.Proof == nil {
		t.Fatalf("other version's memo blocked closure: %+v %v", observed, err)
	}
	if _, err = os.Lstat(memoPath(td)); err != nil {
		t.Fatalf("own memo was not recorded beside another version's: %v", err)
	}
	store.SetFaultInjector(&connectorVerificationFailure{failure: errors.New("canonical verification ran")})
	warm, err := store.ProveTaskExecutionClosureContext(t.Context(), td.TaskID)
	if err != nil || !sameClosureObservation(warm, observed) {
		t.Fatalf("own memo did not match beside another version's: %+v %v", warm, err)
	}
}

func rewriteMemo(t *testing.T, path string, change func(*closurememo.Memo)) {
	t.Helper()
	data, err := os.ReadFile(path)
	testassert.Must(t, err)
	var memo closurememo.Memo
	testassert.Must(t, controlrecord.DecodeStrict(data, &memo))
	change(&memo)
	rewritten, err := controlrecord.MarshalCanonical(memo)
	testassert.Must(t, err)
	testassert.Must(t, os.WriteFile(path, rewritten, 0o600))
}

// A failed memo write whose own stage cannot be removed leaves a stage behind,
// so recording reports a fault instead of a proof.
func TestClosureMemoRetainedStageIsFault(t *testing.T) {
	store, td := memoTask(t, lifetimeclosure.LifetimeClosureRegisteredNative)
	store.SetFaultInjector(&closureMemoWriteFailure{at: "link", keepStage: true})
	observed, err := store.ProveTaskExecutionClosureContext(t.Context(), td.TaskID)
	if err == nil || observed.Proof != nil {
		t.Fatalf("retained memo stage was hidden: %+v %v", observed, err)
	}
	if !errors.Is(err, errClosureMemoStageRetained) {
		t.Fatalf("retained memo stage lost its cleanup failure: %v", err)
	}
}

// An observation that ends while its memo write fails stays a pure
// interruption: the write failure is not joined into a fault.
func TestClosureMemoEndedObservationStaysInterruption(t *testing.T) {
	store, td := memoTask(t, lifetimeclosure.LifetimeClosureRegisteredNative)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	store.SetFaultInjector(&closureMemoWriteFailure{at: "link", onFailure: cancel})
	_, err := store.ProveTaskExecutionClosureContext(ctx, td.TaskID)
	if !prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, context.Canceled) }) {
		t.Fatalf("ended observation = %v, want pure cancellation", err)
	}
	requireNoLifetimeStage(t, td)
}

// Regression: an observation that ended while a recovered closure loaded its
// completion dependencies was reported as an evidence fault on that task.
func TestLifetimeCompletionDependencyKeepsInterruption(t *testing.T) {
	for _, interruption := range []error{context.Canceled, context.DeadlineExceeded, errors.Join(context.Canceled, context.DeadlineExceeded)} {
		if err := lifetimefault.Completion(interruption); errors.Is(err, task.ErrEvidenceFault) || !errors.Is(err, interruption) {
			t.Fatalf("interruption %v became %v", interruption, err)
		}
	}
	for _, fault := range []error{os.ErrNotExist, errors.Join(context.Canceled, os.ErrPermission)} {
		if err := lifetimefault.Completion(fault); !errors.Is(err, task.ErrEvidenceFault) {
			t.Fatalf("dependency fault %v lost its evidence fault: %v", fault, err)
		}
	}
}

// Regression: an observation that ended during the candidate's raw-record
// read was joined with ErrEvidenceFault and blamed on the task.
func TestClosureCandidateRawReadKeepsInterruption(t *testing.T) {
	store, td := memoTask(t, lifetimeclosure.LifetimeClosureRegisteredNative)
	ctx := cancelpoint.At(t.Context(), cancelpoint.Site{Caller: ".(*TaskDir).readConnectorClosureCandidatePreparedContext", Callee: ".(*Store).readBytesContext"})
	_, err := store.ReadTaskExecutionClosureContext(ctx, td.TaskID)
	if !ctx.Fired() {
		t.Fatal("observation never reached the candidate raw-record read")
	}
	if !prooferr.ContextInterruptionOnly(err) {
		t.Fatalf("ended raw-record read = %v, want pure interruption", err)
	}
}

func TestObservationInterruptedRequiresOnlyInterruptions(t *testing.T) {
	for _, err := range []error{context.Canceled, context.DeadlineExceeded, errors.Join(context.Canceled, context.DeadlineExceeded), fmt.Errorf("read: %w", context.Canceled)} {
		if !prooferr.ContextInterruptionOnly(err) {
			t.Fatalf("%v was not an interruption", err)
		}
	}
	for _, err := range []error{nil, os.ErrNotExist, errors.Join(context.Canceled, os.ErrPermission), errors.Join(task.ErrEvidenceFault, context.Canceled)} {
		if prooferr.ContextInterruptionOnly(err) {
			t.Fatalf("%v was treated as an interruption", err)
		}
	}
}
