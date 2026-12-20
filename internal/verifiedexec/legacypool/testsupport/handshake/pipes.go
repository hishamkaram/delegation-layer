package handshake

import (
	"errors"
	"fmt"
	"os"
)

// Pair holds the four endpoints of the two pipes a release child needs:
// ChildIn and ChildOut belong to the child; start and ready stay with the
// parent.
type Pair struct {
	ChildIn  *os.File
	Start    *os.File
	Ready    *os.File
	ChildOut *os.File
}

// Open allocates the child's stdin pipe, then its stdout pipe. When
// the second allocation fails it closes both endpoints of the first and returns
// every error.
func Open(pipe func() (*os.File, *os.File, error)) (Pair, error) {
	childIn, start, err := pipe()
	if err != nil {
		return Pair{}, fmt.Errorf("allocate the start pipe: %w", err)
	}
	ready, childOut, err := pipe()
	if err != nil {
		return Pair{}, errors.Join(fmt.Errorf("allocate the ready pipe: %w", err), childIn.Close(), start.Close())
	}
	return Pair{ChildIn: childIn, Start: start, Ready: ready, ChildOut: childOut}, nil
}

func (p Pair) Close() error {
	return errors.Join(p.ChildIn.Close(), p.Start.Close(), p.Ready.Close(), p.ChildOut.Close())
}
