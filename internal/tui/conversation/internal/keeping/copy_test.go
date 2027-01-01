package keeping

import (
	"context"
	"errors"
	"strings"
	"testing"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/unsent"
	"github.com/hishamkaram/delegation-layer/internal/testutil/unsentfolder"
)

const task = "task"

var message = strings.Repeat("1", 32)

func guidance(text string) unsent.Written {
	return unsent.Written{Drafts: []unsent.Draft{{Place: unsent.Place{Use: unsent.Guidance}, Text: text}}}
}

func letter(text string) unsent.Written {
	return unsent.Written{Letter: &unsent.Letter{Message: taskinteraction.InteractionMessage{ID: message}, Drafts: guidance(text).Drafts}}
}

// open is how a new window begins. It returns what an earlier one left.
func open(t *testing.T, folder *unsentfolder.Folder) (*Copy, unsent.Written) {
	t.Helper()
	window := &Copy{}
	return window, reopen(t, folder.Window(), window)
}

func reopen(t *testing.T, process *unsentfolder.Window, window *Copy) unsent.Written {
	t.Helper()
	window.Open(t.Context(), process.Task(task))
	left := window.Take()
	if left.Unread != nil {
		t.Fatal(left.Unread)
	}
	return left.Written
}

func save(t *testing.T, window *Copy, written unsent.Written) {
	t.Helper()
	window.Want(written)
	if err := window.Save(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func holds(t *testing.T, folder *unsentfolder.Folder, want unsent.Written) {
	t.Helper()
	if kept := folder.Only(task); !kept.Equal(want) {
		t.Fatalf("the folder holds %+v, want %+v", kept, want)
	}
}

func TestTheNextWindowFindsTheText(t *testing.T) {
	folder := &unsentfolder.Folder{}
	process, window := folder.Window(), &Copy{}
	reopen(t, process, window)
	save(t, window, guidance("use tabs"))
	if _, found := open(t, folder); !found.Empty() {
		t.Fatalf("another window took the text of an open one: %+v", found)
	}
	process.End()
	next, found := open(t, folder)
	if !found.Equal(guidance("use tabs")) || next.Want(found) {
		t.Fatalf("found %+v, or it is to be kept again", found)
	}
	save(t, next, unsent.Written{})
	holds(t, folder, unsent.Written{})
}

// A person can leave a task between the look into the folder and the moment when
// the window takes what was found.
func TestWhatWasFoundButNotTakenStays(t *testing.T) {
	folder := &unsentfolder.Folder{}
	folder.Leave(task, guidance("use tabs"))
	folder.Leave(task, guidance("be quick"))
	process, window := folder.Window(), &Copy{}
	window.Open(t.Context(), process.Task(task))
	if window.Want(unsent.Written{}) {
		t.Fatal("the window would delete a text that it has not seen")
	}
	save(t, window, unsent.Written{})
	if left := reopen(t, process, window); !left.Equal(guidance("use tabs")) {
		t.Fatalf("taken %+v", left)
	}
	if kept := folder.Of(task); len(kept) != 2 {
		t.Fatalf("the folder holds %+v", kept)
	}
}

// The window can be at the task again before it heard that its message ended.
func TestAWindowThatHoldsTextLooksForNoOther(t *testing.T) {
	folder := &unsentfolder.Folder{}
	process, window := folder.Window(), &Copy{}
	reopen(t, process, window)
	window.Want(letter("use tabs"))
	if err := window.Operate(t.Context(), message, ends(Done)); err != nil {
		t.Fatal(err)
	}
	folder.Leave(task, guidance("be quick"))
	if left := reopen(t, process, window); !left.Empty() {
		t.Fatalf("taken %+v", left)
	}
	window.Want(unsent.Written{})
	if left := reopen(t, process, window); !left.Equal(guidance("be quick")) {
		t.Fatalf("taken %+v", left)
	}
}

// The answer to the first look can be lost, because the person moved on.
func TestWhatCannotBeReadIsToldOnce(t *testing.T) {
	folder, damage := &unsentfolder.Folder{}, errors.New("damaged file")
	folder.Damage(task, damage)
	folder.Leave(task, guidance("use tabs"))
	process, window := folder.Window(), &Copy{}
	window.Open(t.Context(), process.Task(task))
	window.Open(t.Context(), process.Task(task))
	if left := window.Take(); !errors.Is(left.Unread, damage) || !left.Written.Equal(guidance("use tabs")) {
		t.Fatalf("taken %+v", left)
	}
	window.Open(t.Context(), process.Task(task))
	if left := window.Take(); left.Unread != nil || !left.Written.Empty() {
		t.Fatalf("taken again: %+v", left)
	}
}

func TestAWatchThatIsOverFindsNothing(t *testing.T) {
	folder := &unsentfolder.Folder{}
	folder.Leave(task, guidance("use tabs"))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	window := &Copy{}
	window.Open(ctx, folder.Window().Task(task))
	if left := window.Take(); !left.Written.Empty() {
		t.Fatalf("taken %+v", left)
	}
	if _, found := open(t, folder); !found.Equal(guidance("use tabs")) {
		t.Fatalf("found %+v", found)
	}
}

// Nobody knows then what the folder holds, so going back to the text before has
// to be kept too.
func TestAFailedSaveIsMadeUpFor(t *testing.T) {
	folder, failure := &unsentfolder.Folder{}, errors.New("the disk is full")
	window, _ := open(t, folder)
	save(t, window, guidance("a"))
	folder.Fail(failure)
	window.Want(guidance("ab"))
	if err := window.Save(t.Context()); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	folder.Fail(nil)
	if !window.Want(guidance("a")) {
		t.Fatal("the folder may hold the newer text")
	}
	save(t, window, guidance("a"))
	holds(t, folder, guidance("a"))
	if window.Want(guidance("a")) {
		t.Fatal("it is to be kept again")
	}
}

func TestNothingIsSavedBeforeTheFolderIsKnown(t *testing.T) {
	window := &Copy{}
	if !window.Want(guidance("a")) {
		t.Fatal("the text needs no save")
	}
	if err := window.Save(t.Context()); !errors.Is(err, errNotOpen) {
		t.Fatal(err)
	}
}

func TestASlotIsFreeOnceItsTextIsGone(t *testing.T) {
	folder := &unsentfolder.Folder{}
	process, window := folder.Window(), &Copy{}
	reopen(t, process, window)
	save(t, window, guidance("a"))
	save(t, window, unsent.Written{})
	folder.Leave(task, guidance("b"))
	if left := reopen(t, process, window); !left.Equal(guidance("b")) {
		t.Fatalf("taken %+v", left)
	}
}

func ends(fate Fate) Run { return func(context.Context, error) Fate { return fate } }

// The screen may be closing, so the operation does not wait for it.
func TestAnOperationKeepsItsOwnEnd(t *testing.T) {
	for name, row := range map[string]struct {
		fate Fate
		want unsent.Written
	}{
		"unclear":  {Unclear, letter("use tabs")},
		"done":     {Done, unsent.Written{}},
		"returned": {Returned, guidance("use tabs")},
	} {
		t.Run(name, func(t *testing.T) {
			folder := &unsentfolder.Folder{}
			window, _ := open(t, folder)
			window.Want(letter("use tabs"))
			err := window.Operate(t.Context(), message, func(_ context.Context, refused error) Fate {
				if refused != nil {
					t.Error(refused)
				}
				holds(t, folder, letter("use tabs"))
				return row.fate
			})
			if err != nil {
				t.Fatal(err)
			}
			holds(t, folder, row.want)
			// The screen has not heard of it yet, and then it has.
			if window.Want(letter("use tabs")) || window.Want(row.want) {
				t.Fatal("it is to be kept again")
			}
		})
	}
}

// What was written beside the message while it ran is kept with its end.
func TestTextBesideAnOperationIsKeptWithItsEnd(t *testing.T) {
	folder := &unsentfolder.Folder{}
	window, _ := open(t, folder)
	beside := letter("use tabs")
	window.Want(beside)
	answer := unsent.Draft{Place: unsent.Place{Use: unsent.Answer, Question: 4}, Text: "green"}
	err := window.Operate(t.Context(), message, func(context.Context, error) Fate {
		beside.Drafts = []unsent.Draft{answer}
		window.Want(beside)
		return Returned
	})
	if err != nil {
		t.Fatal(err)
	}
	holds(t, folder, unsent.Written{Drafts: append(guidance("use tabs").Drafts, answer)})
}

func TestAnOperationHearsThatItCannotBeKept(t *testing.T) {
	folder, failure := &unsentfolder.Folder{}, errors.New("the disk is full")
	window, _ := open(t, folder)
	window.Want(letter("use tabs"))
	folder.FailOnce(failure)
	err := window.Operate(t.Context(), message, func(_ context.Context, refused error) Fate {
		if !errors.Is(refused, failure) {
			t.Errorf("refused: %v", refused)
		}
		return Returned
	})
	if err != nil {
		t.Fatal(err)
	}
	holds(t, folder, guidance("use tabs"))
}

func TestAnEndThatCannotBeKeptIsMadeUpFor(t *testing.T) {
	folder, failure := &unsentfolder.Folder{}, errors.New("the disk is full")
	window, _ := open(t, folder)
	window.Want(letter("use tabs"))
	err := window.Operate(t.Context(), message, func(context.Context, error) Fate {
		folder.Fail(failure)
		return Done
	})
	if !errors.Is(err, failure) {
		t.Fatal(err)
	}
	holds(t, folder, letter("use tabs"))
	folder.Fail(nil)
	if !window.Want(unsent.Written{}) {
		t.Fatal("the end is forgotten")
	}
	save(t, window, unsent.Written{})
	holds(t, folder, unsent.Written{})
}

// The records of the task can show a message before its save has answered.
func TestWhatTheScreenHasSettledDoesNotComeBack(t *testing.T) {
	folder := &unsentfolder.Folder{}
	window, _ := open(t, folder)
	window.Want(letter("use tabs"))
	err := window.Operate(t.Context(), message, func(ctx context.Context, _ error) Fate {
		window.Want(guidance("be quick"))
		if err := window.Save(ctx); err != nil {
			t.Error(err)
		}
		return Returned
	})
	if err != nil {
		t.Fatal(err)
	}
	holds(t, folder, guidance("be quick"))
}

// slowFolder changes what the window wants while the window gets its slot.
type slowFolder struct {
	unsent.Folder
	meanwhile func()
}

func (f slowFolder) Claim(ctx context.Context) (unsent.Slot, error) {
	f.meanwhile()
	return f.Folder.Claim(ctx)
}

func TestTextThatIsDeletedDuringTheFirstSaveStaysDeleted(t *testing.T) {
	folder, window := &unsentfolder.Folder{}, &Copy{}
	window.Open(t.Context(), slowFolder{Folder: folder.Window().Task(task), meanwhile: func() { window.Want(unsent.Written{}) }})
	save(t, window, guidance("use tabs"))
	if window.Want(unsent.Written{}) {
		t.Fatal("the last save would be needed and can be missing")
	}
	holds(t, folder, unsent.Written{})
}

func TestTextThatIsDeletedDuringASaveIsDue(t *testing.T) {
	folder, window := &unsentfolder.Folder{}, &Copy{}
	window.Open(t.Context(), folder.Window().Task(task))
	window.Want(guidance("use tabs"))
	window.begin()
	if !window.Want(unsent.Written{}) {
		t.Fatal("the closing save would not begin")
	}
}
