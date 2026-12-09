package taskdir

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

// memoTask returns a task whose canonical lifetime closure has the given kind.
func memoTask(t *testing.T, kind task.LifetimeClosureKind) (*Store, *TaskDir) {
	t.Helper()
	store := testStore(t)
	td := preparedTask(t, store)
	recordHandoffLifetime(t, td, kind)
	return store, td
}

// sameClosureObservation compares proof and pending reason, and requires
// neither observation to carry a memo record failure.
func sameClosureObservation(got, want ConnectorExecutionClosureObservation) bool {
	return got.MemoRecordFailure == nil && want.MemoRecordFailure == nil &&
		reflect.DeepEqual(got.Proof, want.Proof) && got.PendingReason == want.PendingReason
}

func memoPath(td *TaskDir) string {
	return filepath.Join(td.Dir, lifetimeDirectory, closureMemoName)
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
	kinds := map[task.LifetimeClosureKind]ConnectorClosureKind{
		task.LifetimeClosureRegisteredNative:      ConnectorClosureRegisteredNative,
		task.LifetimeClosureRegisteredRecovered:   ConnectorClosureRegisteredRecovered,
		task.LifetimeClosureLegacyPreviousBoot:    ConnectorClosureLegacyPreviousBoot,
		task.LifetimeClosureUnregisteredRecovered: ConnectorClosureUnregisteredRecovered,
	}
	for lifetimeKind, want := range kinds {
		t.Run(string(want), func(t *testing.T) {
			store, td := memoTask(t, lifetimeKind)
			passive, err := store.ReadTaskExecutionClosureContext(t.Context(), td.TaskID)
			must(t, err)
			if passive.Proof == nil || passive.Proof.Kind != want {
				t.Fatalf("canonical proof = %+v, want kind %s", passive, want)
			}
			requireMemoAbsent(t, td)
			recorded, err := store.ProveTaskExecutionClosureContext(t.Context(), td.TaskID)
			must(t, err)
			if !sameClosureObservation(recorded, passive) {
				t.Fatalf("recording proof = %+v, want %+v", recorded, passive)
			}
			if _, err = os.Lstat(memoPath(td)); err != nil {
				t.Fatalf("maintenance owner did not record memo: %v", err)
			}
			store.SetFaultInjector(&connectorVerificationFailure{failure: errors.New("canonical verification ran")})
			warm, err := store.ReadTaskExecutionClosureContext(t.Context(), td.TaskID)
			must(t, err)
			if !sameClosureObservation(warm, passive) {
				t.Fatalf("memo proof = %+v, want %+v", warm, passive)
			}
		})
	}
}

func TestClosureMemoPassiveObservationWritesNothing(t *testing.T) {
	store, td := memoTask(t, task.LifetimeClosureRegisteredNative)
	before := snapshotTree(t, store.Root)
	observed, err := store.ReadTaskExecutionClosureContext(t.Context(), td.TaskID)
	must(t, err)
	if observed.Proof == nil {
		t.Fatalf("closed task was not proven: %+v", observed)
	}
	if !reflect.DeepEqual(before, snapshotTree(t, store.Root)) {
		t.Fatal("passive closure observation changed the state root")
	}
}

func TestClosureMemoIsNotRecordedWithoutLifetimeClosure(t *testing.T) {
	store, td := memoTask(t, task.LifetimeClosureOpen)
	observed, err := store.ProveTaskExecutionClosureContext(t.Context(), td.TaskID)
	must(t, err)
	if observed.Proof != nil {
		t.Fatalf("open lifetime yielded closure: %+v", observed)
	}
	requireMemoAbsent(t, td)
}

// recordedMemoTask returns a registered-native task with a recorded memo.
func recordedMemoTask(t *testing.T) (*Store, *TaskDir, []byte) {
	t.Helper()
	store, td := memoTask(t, task.LifetimeClosureRegisteredNative)
	_, err := store.ProveTaskExecutionClosureContext(t.Context(), td.TaskID)
	must(t, err)
	memo, err := os.ReadFile(memoPath(td))
	must(t, err)
	return store, td, memo
}

// A memo never stands in for evidence it no longer matches: every mismatch
// reaches the canonical verification, made observable here by failing its
// barrier, and the memo is left as it was.
func TestClosureMemoMismatchDefersToCanonicalRefusal(t *testing.T) {
	for name, damage := range map[string]func(t *testing.T, td *TaskDir){
		"deleted registration": func(t *testing.T, td *TaskDir) {
			must(t, os.Remove(filepath.Join(td.Dir, lifetimeDirectory, lifetimeRegistrationName)))
		},
		"changed termination": func(t *testing.T, td *TaskDir) {
			path := filepath.Join(td.Dir, lifetimeDirectory, lifetimeTerminationName)
			data, err := os.ReadFile(path)
			must(t, err)
			must(t, os.WriteFile(path, append(data[:len(data)-1:len(data)-1], ' ', '}'), 0o600))
		},
		"extra launch": func(t *testing.T, td *TaskDir) {
			must(t, os.WriteFile(filepath.Join(td.Dir, lifetimeDirectory, lifetimeLaunchName(7)), []byte("{}"), 0o600))
		},
		"unexpected lifetime entry": func(t *testing.T, td *TaskDir) {
			must(t, os.WriteFile(filepath.Join(td.Dir, lifetimeDirectory, "unexpected.json"), []byte("{}"), 0o600))
		},
		"bound absence filled": func(t *testing.T, td *TaskDir) {
			must(t, os.WriteFile(filepath.Join(td.Dir, "provider.start"), []byte("{}"), 0o600))
		},
	} {
		t.Run(name, func(t *testing.T) {
			store, td, memo := recordedMemoTask(t)
			damage(t, td)
			store.SetFaultInjector(&connectorVerificationFailure{failure: errors.New("canonical verification ran")})
			observed, err := store.ReadTaskExecutionClosureContext(t.Context(), td.TaskID)
			if err == nil || observed.Proof != nil {
				t.Fatalf("mismatched memo was trusted: %+v %v", observed, err)
			}
			after, readErr := os.ReadFile(memoPath(td))
			must(t, readErr)
			if !reflect.DeepEqual(after, memo) {
				t.Fatal("mismatched memo was rewritten")
			}
		})
	}
}

// Valid evidence added after the memo changes the closure; the canonical
// proof decides it and the existing memo is neither trusted nor replaced.
func TestClosureMemoValidAdditionUsesCanonicalProof(t *testing.T) {
	store, td := memoTask(t, task.LifetimeClosureLegacyPreviousBoot)
	_, err := store.ProveTaskExecutionClosureContext(t.Context(), td.TaskID)
	must(t, err)
	memo, err := os.ReadFile(memoPath(td))
	must(t, err)
	recordHandoffPreviousBootAbsence(t, td)
	observed, err := store.ProveTaskExecutionClosureContext(t.Context(), td.TaskID)
	must(t, err)
	if observed.Proof == nil || observed.Proof.Kind != ConnectorClosureRegisteredRecovered {
		t.Fatalf("valid added completion was not proven canonically: %+v", observed)
	}
	after, err := os.ReadFile(memoPath(td))
	must(t, err)
	if !reflect.DeepEqual(after, memo) {
		t.Fatal("existing memo was replaced")
	}
}

func TestClosureMemoInvalidMemoFailsClosed(t *testing.T) {
	for name, corrupt := range map[string]func(t *testing.T, path string){
		"malformed":   func(t *testing.T, path string) { must(t, os.WriteFile(path, []byte("{"), 0o600)) },
		"unsafe mode": func(t *testing.T, path string) { must(t, os.Chmod(path, 0o644)) },
		"unbound request": func(t *testing.T, path string) {
			rewriteMemo(t, path, func(memo *closureMemo) {
				memo.Records = slices.DeleteFunc(memo.Records, func(record closureMemoRecord) bool { return record.Name == "task.json" })
			})
		},
		"unbound lifetime record": func(t *testing.T, path string) {
			rewriteMemo(t, path, func(memo *closureMemo) {
				memo.Records = slices.DeleteFunc(memo.Records, func(record closureMemoRecord) bool {
					return record.Name == filepath.Join(lifetimeDirectory, lifetimeRegistrationName)
				})
			})
		},
		"other task": func(t *testing.T, path string) {
			data, err := os.ReadFile(path)
			must(t, err)
			var memo closureMemo
			must(t, task.DecodeStrict(data, &memo))
			memo.TaskID = "ffffffffffffffffffffffffffffffff"
			rewritten, err := task.MarshalCanonical(memo)
			must(t, err)
			must(t, os.WriteFile(path, rewritten, 0o600))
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
	owner, err := td.AcquireLifetimeOwner(t.Context())
	must(t, err)
	t.Cleanup(func() { must(t, owner.Release()) })
	observed, err := store.ReadTaskExecutionClosureContext(t.Context(), td.TaskID)
	must(t, err)
	if observed.Proof != nil || observed.PendingReason != ConnectorClosureOwnerBusy {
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
			must(t, os.WriteFile(filepath.Join(td.Dir, lifetimeDirectory, ".DS_Store"), []byte("x"), 0o600))
		}, false},
		"memo link failure": {func(_ *testing.T, store *Store, _ *TaskDir) {
			store.SetFaultInjector(&closureMemoWriteFailure{at: "link"})
		}, true},
		"memo stage write failure": {func(_ *testing.T, store *Store, _ *TaskDir) {
			store.SetFaultInjector(&closureMemoWriteFailure{at: "write"})
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			store, td := memoTask(t, task.LifetimeClosureRegisteredNative)
			passive, err := store.ReadTaskExecutionClosureContext(t.Context(), td.TaskID)
			must(t, err)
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
	store, td := memoTask(t, task.LifetimeClosureRegisteredNative)
	store.SetFaultInjector(&closureMemoWriteFailure{at: "post-link"})
	recorded, err := store.ProveTaskExecutionClosureContext(t.Context(), td.TaskID)
	if err != nil || recorded.Proof == nil || !errors.Is(recorded.MemoRecordFailure, task.ErrUncertainDurability) {
		t.Fatalf("uncertain memo durability replaced proof or went unreported: %+v %v", recorded, err)
	}
	requireNoLifetimeStage(t, td)
	store.SetFaultInjector(&connectorVerificationFailure{failure: errors.New("canonical verification ran")})
	warm, err := store.ReadTaskExecutionClosureContext(t.Context(), td.TaskID)
	if err != nil || !reflect.DeepEqual(warm.Proof, recorded.Proof) {
		t.Fatalf("linked memo was not used: %+v %v", warm, err)
	}
}

func requireNoLifetimeStage(t *testing.T, td *TaskDir) {
	t.Helper()
	stages, err := filepath.Glob(filepath.Join(td.Dir, lifetimeDirectory, "stage.*.tmp"))
	must(t, err)
	if len(stages) != 0 {
		t.Fatalf("failed memo write left stages: %v", stages)
	}
}

var errClosureMemoStageRetained = errors.New("fixture memo stage retained")

type closureMemoWriteFailure struct {
	BaseFaultInjector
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
	if f.at == "write" && filepath.Base(destination) == closureMemoName {
		return 0, errors.New("fixture memo stage write failure")
	}
	return len(data), nil
}

func (f *closureMemoWriteFailure) OnLink(stage, destination string) error {
	if f.at == "link" && filepath.Base(destination) == closureMemoName {
		f.memoStage = stage
		if f.onFailure != nil {
			f.onFailure()
		}
		return errors.New("fixture memo link failure")
	}
	return nil
}

func (f *closureMemoWriteFailure) OnPostLinkDirBarrier(destination string) error {
	if f.at == "post-link" && filepath.Base(destination) == closureMemoName {
		return errors.New("fixture memo directory barrier failure")
	}
	return nil
}

// Each schema version owns its own memo name: another version's memo is
// neither evidence nor an invalid memo, so upgrades and downgrades keep
// proving canonically and record their own version.
func TestClosureMemoIgnoresOtherSchemaVersions(t *testing.T) {
	store, td := memoTask(t, task.LifetimeClosureRegisteredNative)
	other := filepath.Join(td.Dir, lifetimeDirectory, "closure-verified.v2.json")
	must(t, os.WriteFile(other, []byte("{\"schema_version\":2}"), 0o600))
	observed, err := store.ProveTaskExecutionClosureContext(t.Context(), td.TaskID)
	if err != nil || observed.Proof == nil {
		t.Fatalf("other version's memo blocked closure: %+v %v", observed, err)
	}
	if _, err = os.Lstat(memoPath(td)); err != nil {
		t.Fatalf("own memo was not recorded beside another version's: %v", err)
	}
	store.SetFaultInjector(&connectorVerificationFailure{failure: errors.New("canonical verification ran")})
	warm, err := store.ReadTaskExecutionClosureContext(t.Context(), td.TaskID)
	if err != nil || !sameClosureObservation(warm, observed) {
		t.Fatalf("own memo did not match beside another version's: %+v %v", warm, err)
	}
}

func rewriteMemo(t *testing.T, path string, change func(*closureMemo)) {
	t.Helper()
	data, err := os.ReadFile(path)
	must(t, err)
	var memo closureMemo
	must(t, task.DecodeStrict(data, &memo))
	change(&memo)
	rewritten, err := task.MarshalCanonical(memo)
	must(t, err)
	must(t, os.WriteFile(path, rewritten, 0o600))
}

// A failed memo write whose own stage cannot be removed leaves a stage behind,
// so recording reports a fault instead of a proof.
func TestClosureMemoRetainedStageIsFault(t *testing.T) {
	store, td := memoTask(t, task.LifetimeClosureRegisteredNative)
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
	store, td := memoTask(t, task.LifetimeClosureRegisteredNative)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	store.SetFaultInjector(&closureMemoWriteFailure{at: "link", onFailure: cancel})
	_, err := store.ProveTaskExecutionClosureContext(ctx, td.TaskID)
	if !task.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, context.Canceled) }) {
		t.Fatalf("ended observation = %v, want pure cancellation", err)
	}
	requireNoLifetimeStage(t, td)
}

// Regression: an observation that ended while a recovered closure loaded its
// completion dependencies was reported as an evidence fault on that task.
func TestLifetimeCompletionDependencyKeepsInterruption(t *testing.T) {
	for _, interruption := range []error{context.Canceled, context.DeadlineExceeded, errors.Join(context.Canceled, context.DeadlineExceeded)} {
		if err := lifetimeCompletionDependencyError(interruption); errors.Is(err, task.ErrEvidenceFault) || !errors.Is(err, interruption) {
			t.Fatalf("interruption %v became %v", interruption, err)
		}
	}
	for _, fault := range []error{os.ErrNotExist, errors.Join(context.Canceled, os.ErrPermission)} {
		if err := lifetimeCompletionDependencyError(fault); !errors.Is(err, task.ErrEvidenceFault) {
			t.Fatalf("dependency fault %v lost its evidence fault: %v", fault, err)
		}
	}
}

// callSiteCancel ends the observation the first time a context check runs
// inside caller. With callee set, it fires only when callee is called
// directly by caller, so earlier reads under the same caller do not fire it.
// With after set, it stays inert until a context check runs inside after, so
// a later call of the same caller/callee pair is selected.
type callSiteCancel struct {
	context.Context
	caller, callee, after string
	armed, fired          atomic.Bool
}

func (c *callSiteCancel) Err() error {
	if c.fired.Load() {
		return context.Canceled
	}
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	var stack []string
	for {
		frame, more := frames.Next()
		stack = append(stack, frame.Function)
		if !more {
			break
		}
	}
	if c.after != "" && !c.armed.Load() {
		if slices.ContainsFunc(stack, func(function string) bool { return strings.HasSuffix(function, c.after) }) {
			c.armed.Store(true)
		}
		return c.Context.Err()
	}
	calleeSeen := c.callee == ""
	for _, function := range stack {
		if calleeSeen && strings.HasSuffix(function, c.caller) {
			c.fired.Store(true)
			return context.Canceled
		}
		if c.callee != "" {
			if calleeSeen {
				return c.Context.Err()
			}
			calleeSeen = strings.HasSuffix(function, c.callee)
		}
	}
	return c.Context.Err()
}

// Regression: an observation that ended during the candidate's raw-record
// read was joined with ErrEvidenceFault and blamed on the task.
func TestClosureCandidateRawReadKeepsInterruption(t *testing.T) {
	store, td := memoTask(t, task.LifetimeClosureRegisteredNative)
	ctx := &callSiteCancel{Context: t.Context(), caller: ".(*TaskDir).readConnectorClosureCandidatePreparedContext", callee: ".(*Store).readBytesContext"}
	_, err := store.ReadTaskExecutionClosureContext(ctx, td.TaskID)
	if !ctx.fired.Load() {
		t.Fatal("observation never reached the candidate raw-record read")
	}
	if !observationInterrupted(err) {
		t.Fatalf("ended raw-record read = %v, want pure interruption", err)
	}
}

func TestObservationInterruptedRequiresOnlyInterruptions(t *testing.T) {
	for _, err := range []error{context.Canceled, context.DeadlineExceeded, errors.Join(context.Canceled, context.DeadlineExceeded), fmt.Errorf("read: %w", context.Canceled)} {
		if !observationInterrupted(err) {
			t.Fatalf("%v was not an interruption", err)
		}
	}
	for _, err := range []error{nil, os.ErrNotExist, errors.Join(context.Canceled, os.ErrPermission), errors.Join(task.ErrEvidenceFault, context.Canceled)} {
		if observationInterrupted(err) {
			t.Fatalf("%v was treated as an interruption", err)
		}
	}
}
