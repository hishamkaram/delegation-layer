package unsent

import "context"

// Slot is the place in a task's folder where one window keeps its text. No other
// window reads or writes it until it is released or the process ends.
type Slot interface {
	// Keep replaces everything in the slot. Beside an error either the old text or
	// the new one is there.
	Keep(ctx context.Context, written Written) error
	Release() error
}

// Found is what a window that is gone left in its slot. Slot is nil if there is
// nothing.
type Found struct {
	Slot    Slot
	Written Written
	// More means that other windows that are gone left something too.
	More bool
}

// Folder is where a task keeps the slots. Neither method waits for a window.
type Folder interface {
	// Recover takes a slot that holds something and changes nothing. What cannot
	// be read stays where it is, and the error names it beside the slot.
	Recover(ctx context.Context) (Found, error)
	// Claim takes an empty slot.
	Claim(ctx context.Context) (Slot, error)
}
