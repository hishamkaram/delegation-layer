package dirscan

import (
	"errors"
	"io"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Directory is the part of an opened directory a streaming scan uses.
// *os.File satisfies it; callers keep opening and missing-directory handling.
type Directory interface {
	Readdirnames(n int) ([]string, error)
	Close() error
}

// Scan streams a directory one name at a time to visit and
// closes it exactly once. Names returned with a read error are visited before
// that error is considered. A visitor, read, close or cancellation fault stops
// the scan and every cause is joined; only a read error whose every cause is
// io.EOF ends the scan cleanly. canceled reports the caller's cancellation
// before each read and after Close; a caller without a context passes
// NotCanceled.
func Scan(canceled func() error, dir Directory, visit func(string) error) error {
	var err error
	for {
		if err = canceled(); err != nil {
			return errors.Join(err, dir.Close())
		}
		names, readErr := dir.Readdirnames(1)
		for _, name := range names {
			if err = visit(name); err != nil {
				break
			}
		}
		end := readErr != nil && prooferr.AllErrorCauses(readErr, isEndOfDirectory)
		if readErr != nil && !end {
			err = errors.Join(err, readErr)
		}
		if err != nil || end {
			break
		}
	}
	return errors.Join(err, dir.Close(), canceled())
}

// Absent admits only an error whose every cause is absence; a fault
// joined to absence remains a fault.
func Absent(err error) bool {
	return prooferr.AllErrorCauses(err, isAbsentEntry)
}

func isAbsentEntry(cause error) bool {
	return errors.Is(cause, os.ErrNotExist)
}

func NotCanceled() error {
	return nil
}

func isEndOfDirectory(cause error) bool {
	return errors.Is(cause, io.EOF)
}
