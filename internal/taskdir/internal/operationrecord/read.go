package operationrecord

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/boundedio"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/privatefile"

	"golang.org/x/sys/unix"
)

// Closer releases one descriptor owned by a record observation. It is a
// parameter only so a test can prove that a close fault is never absence.
type Closer func(*os.File) error

// ReadPinned opens name relative to the pinned directory and classifies
// absence only at that leaf open. A present entry must be a private regular
// file within the control-record bound.
func ReadPinned(directory *os.File, name string, closeFile Closer) ([]byte, bool, error) {
	leaf, err := privatefile.OpenLeafAt(directory, name, filepath.Join(directory.Name(), name), unix.O_RDONLY)
	if errors.Is(err, unix.ENOENT) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("opening workspace operation record %s: %w", name, err)
	}
	if err = privatefile.Validate(leaf, false); err != nil {
		return nil, false, errors.Join(fmt.Errorf("validating workspace operation record %s: %w", name, err), closeFile(leaf))
	}
	data, err := boundedio.ReadControlRecord(leaf)
	if err = errors.Join(err, closeFile(leaf)); err != nil {
		return nil, false, fmt.Errorf("reading workspace operation record %s: %w", name, err)
	}
	return data, true, nil
}
