// Package keeping brings what one window holds unsent for a task into the
// window's own slot in the task's folder, and back.
package keeping

import (
	"context"
	"errors"
	"maps"
	"sync"

	"github.com/hishamkaram/delegation-layer/internal/task/unsent"
)

var errNotOpen = errors.New("the task is still being opened; try again in a moment")

// Fate says what became of a message or a start.
type Fate uint8

const (
	// Unclear leaves it as it is.
	Unclear Fate = iota
	// Done takes it out together with what it was made from.
	Done
	// Returned makes what it was made from a draft again.
	Returned
)

// Run does one message or one start. refused says why it must not. It returns
// what became of it.
type Run func(ctx context.Context, refused error) Fate

// Copy is the kept copy of what one window holds for one task. The window is the
// only owner: the slot follows it and never the other way round, except for what
// Open finds before the window holds anything. The screen sets what it wants to be
// kept and never waits. Opening and saving run beside it, one at a time.
type Copy struct {
	// state covers the fields below and is held only for a moment.
	state  sync.Mutex
	wanted unsent.Written
	// fates are the messages and starts that ended before the screen heard of it.
	fates map[string]Fate
	// found waits for the window. Until then the window holds nothing. unread says
	// what could not be read beside it, and waits for the window too.
	found  *unsent.Found
	unread error
	// kept is what the slot holds. uncertain means that nobody knows.
	kept      unsent.Written
	uncertain bool

	// using covers the fields below and is held while the folder is used. The slot
	// is held from the first text until everything in it is settled. The end of the
	// process releases it too.
	using  sync.Mutex
	folder unsent.Folder
	slot   unsent.Slot
}

// Open looks in the folder for what an earlier window left, unless this one holds
// something itself. Take brings the answer. ctx ends with the watch, and one that is
// over finds nothing.
func (c *Copy) Open(ctx context.Context, folder unsent.Folder) {
	c.using.Lock()
	defer c.using.Unlock()
	c.folder = folder
	if c.slot != nil || c.holdsText() {
		return
	}
	found, err := folder.Recover(ctx)
	c.state.Lock()
	defer c.state.Unlock()
	c.unread = err
	if found.Slot != nil {
		c.slot, c.found, c.kept = found.Slot, &found, found.Written
	}
}

// holdsText reports what the window itself holds, also if that has ended already
// and the window has not heard of it.
func (c *Copy) holdsText() bool {
	c.state.Lock()
	defer c.state.Unlock()
	return !c.wanted.Empty()
}

// Left is what earlier windows left, as far as this one is concerned.
type Left struct {
	// Written is empty if this window takes nothing over.
	Written unsent.Written
	// More means that others left something too.
	More bool
	// Unread says what could not be read and stays where it is.
	Unread error
}

// Take gives the window what Open found, once. From then on the window holds it.
func (c *Copy) Take() Left {
	c.state.Lock()
	defer c.state.Unlock()
	left := Left{Unread: c.unread}
	c.unread = nil
	if c.found != nil {
		left.Written, left.More = c.found.Written, c.found.More
		c.wanted, c.found = c.found.Written, nil
	}
	return left
}

// Want sets what the next save keeps, and reports whether one is due.
func (c *Copy) Want(written unsent.Written) (due bool) {
	c.state.Lock()
	c.wanted = written
	maps.DeleteFunc(c.fates, func(id string, _ Fate) bool { return !written.Holds(id) })
	c.state.Unlock()
	_, due = c.pending()
	return due
}

// pending is what the slot should hold, and whether it has to be saved.
func (c *Copy) pending() (mine unsent.Written, due bool) {
	c.state.Lock()
	defer c.state.Unlock()
	return c.compare()
}

// begin takes what the slot should hold once the slot is there. What the window
// wants from then on is due again, also if it goes back to what the slot held.
func (c *Copy) begin() unsent.Written {
	c.state.Lock()
	defer c.state.Unlock()
	mine, _ := c.compare()
	c.kept, c.uncertain = mine, true
	return mine
}

func (c *Copy) saved() {
	c.state.Lock()
	defer c.state.Unlock()
	c.uncertain = false
}

func (c *Copy) compare() (mine unsent.Written, due bool) {
	if c.found != nil {
		return c.found.Written, false
	}
	mine = c.wanted
	for id, fate := range c.fates {
		mine = mine.Without(id, fate == Returned)
	}
	return mine, c.uncertain || !mine.Equal(c.kept)
}

// Save keeps what is wanted by the time it runs, so a later save never brings an
// older text back.
func (c *Copy) Save(ctx context.Context) error {
	c.using.Lock()
	defer c.using.Unlock()
	if _, due := c.pending(); !due {
		return nil
	}
	if c.slot == nil {
		if c.folder == nil {
			return errNotOpen
		}
		slot, err := c.folder.Claim(ctx)
		if err != nil {
			return err
		}
		c.slot = slot
	}
	mine := c.begin()
	if err := c.slot.Keep(ctx, mine); err != nil {
		return err
	}
	c.saved()
	if !mine.Empty() {
		return nil
	}
	slot := c.slot
	c.slot = nil
	return slot.Release()
}

// Operate runs the message or the start with this ID once the slot holds it. A
// crash can then be followed by exactly the same again instead of by another one.
// It keeps what became of it without waiting for the screen, which may be closing.
// The error says that this last step failed.
func (c *Copy) Operate(ctx context.Context, id string, run Run) error {
	fate := run(ctx, c.Save(ctx))
	if fate == Unclear {
		return nil
	}
	c.end(id, fate)
	return c.Save(ctx)
}

// end remembers the fate until the window does not hold the message or the start any
// more. If the records of the task have told it before, nothing is left to do.
func (c *Copy) end(id string, fate Fate) {
	c.state.Lock()
	defer c.state.Unlock()
	if c.fates == nil {
		c.fates = map[string]Fate{}
	}
	c.fates[id] = fate
}
