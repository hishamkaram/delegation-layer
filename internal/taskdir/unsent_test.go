package taskdir_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/unsent"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/retirementtest"
)

func answered(question uint64, text string) unsent.Written {
	return unsent.Written{Drafts: []unsent.Draft{{Place: unsent.Place{Use: unsent.Answer, Question: question}, Text: text}}}
}

// leave is what a window does that writes one text and ends.
func leave(t *testing.T, td *taskdir.TaskDir, text unsent.Written) {
	t.Helper()
	slot, err := td.ClaimUnsent(t.Context())
	testassert.Must(t, err)
	testassert.Must(t, td.KeepUnsent(t.Context(), slot, text))
	testassert.Must(t, slot.Release())
}

func recoverUnsent(t *testing.T, store *taskdir.Store, id string) (taskdir.UnsentText, error) {
	t.Helper()
	reader := storefixture.ReadOnly(t, store.Root, taskdir.OpenReadOnlyStoreContext)
	found, err := reader.RecoverUnsent(t.Context(), id)
	if found.Slot != nil {
		t.Cleanup(func() { testassert.Must(t, found.Slot.Release()) })
	}
	return found, err
}

func unsentFiles(t *testing.T, td *taskdir.TaskDir) []string {
	t.Helper()
	entries, err := os.ReadDir(td.Dir)
	testassert.Must(t, err)
	var names []string
	for _, entry := range entries {
		if strings.Contains(entry.Name(), "unsent") || strings.HasPrefix(entry.Name(), "stage.") {
			names = append(names, entry.Name())
		}
	}
	return names
}

func TestUnsentTextIsKeptInPrivateUntilItIsGone(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	if found, err := recoverUnsent(t, store, td.TaskID); err != nil || found.Slot != nil || len(unsentFiles(t, td)) != 0 {
		t.Fatalf("before any text: %+v, %v, %v", found, err, unsentFiles(t, td))
	}
	text := answered(4, "blue")
	leave(t, td, text)
	info, err := os.Stat(filepath.Join(td.Dir, "unsent-1.json"))
	testassert.Must(t, err)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("others may read it: %v", info.Mode())
	}
	found, err := recoverUnsent(t, store, td.TaskID)
	if err != nil || found.Slot == nil || found.More || !reflect.DeepEqual(found.Written, text) {
		t.Fatalf("found %+v, %v", found, err)
	}
	testassert.Must(t, td.KeepUnsent(t.Context(), found.Slot, unsent.Written{}))
	if names := unsentFiles(t, td); !reflect.DeepEqual(names, []string{".unsent-1.lock"}) {
		t.Fatalf("left behind: %v", names)
	}
}

// Every window has its own handle and its own slot, so none waits for another.
func TestWindowsThatWriteTogetherLoseNothing(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	id := taskfixture.Prepared(t, store.RootID, store.CreateTask).TaskID
	const windows, rounds = 4, 5
	var writers sync.WaitGroup
	failures := make(chan error, windows)
	write := func(window int) (err error) {
		td, err := store.OpenTask(id)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, td.Close()) }()
		slot, err := td.ClaimUnsent(t.Context())
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, slot.Release()) }()
		for round := range rounds {
			if err = td.KeepUnsent(t.Context(), slot, answered(uint64(window+1), fmt.Sprint(round))); err != nil {
				return err
			}
		}
		return nil
	}
	for window := range windows {
		writers.Go(func() { failures <- write(window) })
	}
	writers.Wait()
	close(failures)
	for err := range failures {
		testassert.Must(t, err)
	}
	// A window that ended early can have left its slot to a later one, which then
	// takes another because that one is not empty.
	seen := map[uint64]string{}
	for left := windows; left > 0; left-- {
		found, err := recoverUnsent(t, store, id)
		if err != nil || found.Slot == nil || found.More != (left > 1) {
			t.Fatalf("%d left, found %+v, %v", left, found, err)
		}
		seen[found.Written.Drafts[0].Question] = found.Written.Drafts[0].Text
	}
	if last := fmt.Sprint(rounds - 1); !reflect.DeepEqual(seen, map[uint64]string{1: last, 2: last, 3: last, 4: last}) {
		t.Fatalf("%v", seen)
	}
}

// A window holds its slot for longer than it uses the store.
func TestTextBelongsToItsWindowUntilThatIsGone(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	window, err := taskdir.OpenStoreWithPredicatesContext(t.Context(), store.Root, predicate.Default())
	testassert.Must(t, err)
	its, err := window.OpenTask(td.TaskID)
	testassert.Must(t, err)
	slot, err := its.ClaimUnsent(t.Context())
	testassert.Must(t, err)
	testassert.Must(t, its.KeepUnsent(t.Context(), slot, answered(4, "blue")))
	testassert.Must(t, errors.Join(its.Close(), window.Close()))
	if found, findErr := recoverUnsent(t, store, td.TaskID); findErr != nil || found.Slot != nil {
		t.Fatalf("taken from an open window: %+v, %v", found, findErr)
	}
	leave(t, td, answered(4, "red"))
	testassert.Must(t, slot.Release())
	if found, findErr := recoverUnsent(t, store, td.TaskID); findErr != nil || !found.More || !found.Written.Equal(answered(4, "blue")) {
		t.Fatalf("found %+v, %v", found, findErr)
	}
}

// A person who does not know of it could do the same again.
func TestWhatIsUnclearIsFoundFirst(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	start := unsent.Written{Start: &unsent.Start{TaskID: strings.Repeat("b", 32), Brief: "go on", Budget: "30m"}}
	for _, text := range []unsent.Written{answered(4, "blue"), start, answered(4, "red")} {
		leave(t, td, text)
	}
	for _, want := range []unsent.Written{start, answered(4, "blue"), answered(4, "red")} {
		if found, err := recoverUnsent(t, store, td.TaskID); err != nil || !found.Written.Equal(want) {
			t.Fatalf("found %+v, %v, want %+v", found, err, want)
		}
	}
}

type unsentFault struct {
	faultfixture.BaseFaultInjector
	hook func() error
}

func (f *unsentFault) OnStageBarrier(string) error { return f.hook() }

func TestAFailedSaveKeepsTheTextBefore(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	before := answered(4, "blue")
	slot, err := td.ClaimUnsent(t.Context())
	testassert.Must(t, err)
	testassert.Must(t, td.KeepUnsent(t.Context(), slot, before))
	failure := errors.New("disk is full")
	store.SetFaultInjector(&unsentFault{hook: func() error { return failure }})
	err = td.KeepUnsent(t.Context(), slot, answered(4, "red"))
	store.SetFaultInjector(nil)
	if !errors.Is(err, failure) {
		t.Fatalf("lost the failure: %v", err)
	}
	testassert.Must(t, slot.Release())
	if found, err := recoverUnsent(t, store, td.TaskID); err != nil || !found.Written.Equal(before) || len(unsentFiles(t, td)) != 2 {
		t.Fatalf("%+v, %v, %v", found, err, unsentFiles(t, td))
	}
}

type unconfirmed struct {
	faultfixture.BaseFaultInjector
	failure error
}

func (f *unconfirmed) OnDirBarrier(string) error { return f.failure }

// The text is visible then, but a power failure could still take it. Nobody may
// rely on it until a later save has confirmed it, also one that changes nothing.
func TestATextIsNotKeptBeforeTheDiskHasConfirmedIt(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	slot, err := td.ClaimUnsent(t.Context())
	testassert.Must(t, err)
	defer func() { testassert.Must(t, slot.Release()) }()
	failure := errors.New("the disk did not confirm it")
	for _, text := range []unsent.Written{answered(4, "blue"), {}} {
		store.SetFaultInjector(&unconfirmed{failure: failure})
		for range 2 {
			if err := td.KeepUnsent(t.Context(), slot, text); !errors.Is(err, failure) {
				t.Fatalf("%+v: %v", text, err)
			}
		}
		store.SetFaultInjector(nil)
		testassert.Must(t, td.KeepUnsent(t.Context(), slot, text))
	}
}

func TestTextThatCannotBeReadIsReportedAndStays(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	leave(t, td, answered(4, "blue"))
	path, damaged := filepath.Join(td.Dir, "unsent-1.json"), []byte("{")
	testassert.Must(t, os.WriteFile(path, damaged, 0o600))
	if found, err := recoverUnsent(t, store, td.TaskID); found.Slot != nil || err == nil || !strings.Contains(err.Error(), "unsent-1.json: damaged file: unexpected EOF; it stays in "+td.Dir) {
		t.Fatalf("found %+v, %v", found, err)
	}
	leave(t, td, answered(4, "red"))
	if found, err := recoverUnsent(t, store, td.TaskID); !found.Written.Equal(answered(4, "red")) || err == nil || !strings.Contains(err.Error(), "unsent-1.json") {
		t.Fatalf("found %+v, %v", found, err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != string(damaged) {
		t.Fatalf("%q, %v", data, err)
	}
}

// A process can be killed when the new file is written and not in its place yet.
func TestWhatACrashLeftOfASaveGoesWithTheText(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	slot, err := td.ClaimUnsent(t.Context())
	testassert.Must(t, err)
	defer func() { testassert.Must(t, slot.Release()) }()
	testassert.Must(t, td.KeepUnsent(t.Context(), slot, answered(4, "blue")))
	var stage string
	var left []byte
	store.SetFaultInjector(&unsentFault{hook: func() error {
		stages, failure := filepath.Glob(filepath.Join(td.Dir, "stage.*"))
		if failure != nil || len(stages) != 1 {
			return fmt.Errorf("stages %v, %w", stages, failure)
		}
		stage = stages[0]
		left, failure = os.ReadFile(stage)
		return errors.Join(failure, errors.New("killed"))
	}})
	err = td.KeepUnsent(t.Context(), slot, answered(4, "red"))
	store.SetFaultInjector(nil)
	if err == nil || !strings.Contains(string(left), "red") {
		t.Fatalf("the save did not stop with a new file: %q, %v", left, err)
	}
	for _, next := range []unsent.Written{answered(4, "green"), {}} {
		testassert.Must(t, os.WriteFile(stage, left, 0o600))
		testassert.Must(t, td.KeepUnsent(t.Context(), slot, next))
		if _, err = os.Lstat(stage); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("after %+v the text of the crash is still there: %v", next, err)
		}
	}
}

func TestASlotServesOnlyItsOwnTask(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td, other := taskfixture.Prepared(t, store.RootID, store.CreateTask), taskfixture.Prepared(t, store.RootID, store.CreateTask)
	slot, err := td.ClaimUnsent(t.Context())
	testassert.Must(t, err)
	defer func() { testassert.Must(t, slot.Release()) }()
	if err = other.KeepUnsent(t.Context(), slot, answered(4, "blue")); !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatalf("%v", err)
	}
}

// A task can be pruned while a window is open. Its folder goes with everything
// in it and does not come back.
func TestAPrunedTaskTakesItsUnsentTextAlong(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	retirementtest.CloseLifetime(t, td, lifetimerecord.LifetimeTerminationBudget)
	retirementtest.EnableRetention(t, store)
	slot, err := td.ClaimUnsent(t.Context())
	testassert.Must(t, err)
	testassert.Must(t, td.KeepUnsent(t.Context(), slot, answered(4, "blue")))
	other, err := taskdir.OpenStoreWithPredicatesContext(t.Context(), store.Root, predicate.Default())
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, other.Close()) })
	store.SetFaultInjector(&unsentFault{hook: func() error {
		retirementtest.RetireClosed(t, other, td.TaskID)
		return nil
	}})
	during := td.KeepUnsent(t.Context(), slot, answered(4, "red"))
	store.SetFaultInjector(nil)
	after := td.KeepUnsent(t.Context(), slot, answered(4, "red"))
	_, claimed := td.ClaimUnsent(t.Context())
	if during == nil || after == nil || claimed == nil {
		t.Fatalf("a pruned task took text: %v, %v, or a claim: %v", during, after, claimed)
	}
	testassert.Must(t, slot.Release())
	if _, err = os.Lstat(td.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the folder came back: %v", err)
	}
	result, err := other.ReclaimRetiredTasksContext(t.Context(), "", 10, time.Minute)
	if err != nil || !reflect.DeepEqual(result.Reclaimed, []string{td.TaskID}) {
		t.Fatalf("%+v, %v", result, err)
	}
}
