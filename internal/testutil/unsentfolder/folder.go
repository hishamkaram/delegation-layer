// Package unsentfolder stands in for the folders of tasks where windows keep text
// that is not sent yet.
package unsentfolder

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/hishamkaram/delegation-layer/internal/task/unsent"
)

// Folder holds the slots of every task in a test. The zero Folder is ready.
type Folder struct {
	mu      sync.Mutex
	tasks   map[string][]*slot
	saves   int
	failure error
	once    bool
	busy    func()
}

type slot struct {
	folder  *Folder
	written unsent.Written
	// window is the one that holds the slot, or nil.
	window *Window
	// damage is why nobody can read the slot, or nil.
	damage error
}

// Busy makes every save wait until release is called. The first one that waits
// closes reached.
func (f *Folder) Busy() (reached <-chan struct{}, release func()) {
	waits, free := make(chan struct{}), make(chan struct{})
	arrive := sync.OnceFunc(func() { close(waits) })
	f.mu.Lock()
	defer f.mu.Unlock()
	f.busy = func() {
		arrive()
		<-free
	}
	return waits, sync.OnceFunc(func() { close(free) })
}

// Of returns what is kept for a task in the slots that are not empty.
func (f *Folder) Of(task string) (kept []unsent.Written) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, one := range f.tasks[task] {
		if !one.written.Empty() {
			kept = append(kept, one.written)
		}
	}
	return kept
}

// Only returns what is kept for a task where one window wrote.
func (f *Folder) Only(task string) unsent.Written {
	kept := f.Of(task)
	if len(kept) > 1 {
		panic("more than one window wrote")
	}
	return slices.Concat(kept, []unsent.Written{{}})[0]
}

// Saves counts the saves that succeeded.
func (f *Folder) Saves() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.saves
}

// Leave adds a slot that a window left, which is gone now.
func (f *Folder) Leave(task string, written unsent.Written) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.add(task, &slot{folder: f, written: written})
}

// Damage adds a slot that nobody can read.
func (f *Folder) Damage(task string, damage error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.add(task, &slot{folder: f, damage: damage})
}

func (f *Folder) add(task string, one *slot) {
	if f.tasks == nil {
		f.tasks = map[string][]*slot{}
	}
	f.tasks[task] = append(f.tasks[task], one)
}

// Fail makes every use fail until it gets nil.
func (f *Folder) Fail(failure error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failure = failure
}

// FailOnce makes only the next use fail.
func (f *Folder) FailOnce(failure error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failure, f.once = failure, true
}

// fault is why this use fails, if it does.
func (f *Folder) fault() error {
	failure := f.failure
	if f.once {
		f.failure, f.once = nil, false
	}
	return failure
}

// Window is one process that uses the folder.
type Window struct{ folder *Folder }

func (f *Folder) Window() *Window { return &Window{folder: f} }

// End releases every slot of the window, as the end of a process does.
func (w *Window) End() {
	w.folder.mu.Lock()
	defer w.folder.mu.Unlock()
	for _, slots := range w.folder.tasks {
		for _, one := range slots {
			if one.window == w {
				one.window = nil
			}
		}
	}
}

// Task is the folder of one task as the window sees it.
func (w *Window) Task(task string) unsent.Folder { return view{w, task} }

type view struct {
	window *Window
	task   string
}

func (v view) Recover(ctx context.Context) (found unsent.Found, err error) {
	folder := v.window.folder
	folder.mu.Lock()
	defer folder.mu.Unlock()
	if err = errors.Join(ctx.Err(), folder.fault()); err != nil {
		return unsent.Found{}, err
	}
	// As in a real folder, what is unclear comes first, and what cannot be read is
	// named beside what was found.
	var best *slot
	for _, one := range folder.tasks[v.task] {
		if one.window != nil {
			continue
		}
		err = errors.Join(err, one.damage)
		if one.written.Empty() {
			continue
		}
		found.More = best != nil
		if best == nil || one.written.Unclear() && !best.written.Unclear() {
			best = one
		}
	}
	if best != nil {
		best.window = v.window
		found.Slot, found.Written = best, best.written
	}
	return found, err
}

func (v view) Claim(context.Context) (unsent.Slot, error) {
	folder := v.window.folder
	folder.wait()
	folder.mu.Lock()
	defer folder.mu.Unlock()
	if err := folder.fault(); err != nil {
		return nil, err
	}
	for _, one := range folder.tasks[v.task] {
		if one.window == nil && one.damage == nil && one.written.Empty() {
			one.window = v.window
			return one, nil
		}
	}
	one := &slot{folder: folder, window: v.window}
	folder.add(v.task, one)
	return one, nil
}

func (f *Folder) wait() {
	f.mu.Lock()
	busy := f.busy
	f.mu.Unlock()
	if busy != nil {
		busy()
	}
}

func (s *slot) Keep(_ context.Context, written unsent.Written) error {
	s.folder.wait()
	s.folder.mu.Lock()
	defer s.folder.mu.Unlock()
	if err := s.folder.fault(); err != nil {
		return err
	}
	if s.window == nil {
		panic("a window wrote in a slot that it does not hold")
	}
	// The real folder refuses what it could not read again.
	if _, err := unsent.Encode("root", "task", written); err != nil {
		return err
	}
	s.written = written
	s.folder.saves++
	return nil
}

func (s *slot) Release() error {
	s.folder.mu.Lock()
	defer s.folder.mu.Unlock()
	s.window = nil
	return nil
}
