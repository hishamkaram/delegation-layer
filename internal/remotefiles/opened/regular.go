package opened

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/filepaths"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/transferfault"
)

// OpenRegular opens a single-link regular file and proves the opened descriptor.
// The caller owns the returned descriptor.
func OpenRegular(root *os.Root, name string) (*os.File, error) {
	return OpenMarked(root, name, nil)
}

// OpenMarked marks each I/O failure before it can join a validation refusal.
func OpenMarked(root *os.Root, name string, mark transferfault.Marker) (*os.File, error) {
	return openRegular(root, name, nil, mark, openReadOnly)
}

// OpenWritable reopens an existing private partial without truncating it.
// The caller serializes the stage and owns the returned descriptor.
func OpenWritable(root *os.Root, name string) (*os.File, error) {
	return openRegular(root, name, nil, nil, openWriteOnly)
}

// OpenPublished accepts exactly one extra name during interrupted publication:
// the partial in the same serialized transaction. No other read permits aliases.
func OpenPublished(root *os.Root, final, partial string) (*os.File, bool, error) {
	alias, err := root.Lstat(partial)
	if errors.Is(err, os.ErrNotExist) {
		f, openErr := OpenRegular(root, final)
		return f, false, openErr
	}
	if err != nil {
		return nil, false, err
	}
	f, err := openRegular(root, final, alias, nil, openReadOnly)
	return f, err == nil, err
}

func openRegular(root *os.Root, name string, alias os.FileInfo, mark transferfault.Marker, open func(*os.Root, string) (*os.File, error)) (*os.File, error) {
	if err := ValidateParents(root, name, mark); err != nil {
		return nil, err
	}
	before, err := root.Lstat(name)
	if err != nil {
		return nil, mark.Apply(err)
	}
	if !before.Mode().IsRegular() {
		return nil, transferfault.InvalidSource("not_regular", fmt.Errorf("path %q must be a regular file", name))
	}
	links := uint64(1)
	if alias != nil {
		if !os.SameFile(before, alias) {
			return nil, fmt.Errorf("%w: partial and complete disagree", transferfault.ErrConflict)
		}
		links = 2
	}
	if err = requireLinks(before, links); err != nil {
		return nil, transferfault.InvalidSource("hard_link", fmt.Errorf("path %q: %w", name, err))
	}
	f, err := open(root, name)
	if err != nil {
		return nil, mark.Apply(err)
	}
	after, err := f.Stat()
	if err != nil {
		err = mark.Apply(err)
	} else if err = validateOpenedRegular(name, before, after, links); err == nil {
		// Root.OpenFile resolves in-root symlinks. Check that the selected
		// name still directly identifies this descriptor before using it.
		current, statErr := root.Lstat(name)
		if statErr != nil {
			err = mark.Apply(statErr)
		} else if !os.SameFile(after, current) {
			err = transferfault.InvalidSource("changed", fmt.Errorf("file replaced while opening %q", name))
		}
	}
	if err != nil {
		return nil, errors.Join(err, transferfault.CaptureIO(mark.Apply(f.Close())))
	}
	return f, nil
}

// The opened descriptor, rather than an earlier path observation, owns the
// authority to read. Recheck every source constraint after the native open.
func validateOpenedRegular(name string, before, after os.FileInfo, links uint64) error {
	if !after.Mode().IsRegular() || !os.SameFile(before, after) {
		return transferfault.InvalidSource("changed", fmt.Errorf("file replaced while opening %q", name))
	}
	if err := requireLinks(after, links); err != nil {
		return transferfault.InvalidSource("hard_link", fmt.Errorf("path %q: %w", name, err))
	}
	return nil
}

func ValidateParents(root *os.Root, name string, mark transferfault.Marker) error {
	if err := filepaths.ValidatePath(name); err != nil {
		return err
	}
	parts := strings.Split(name, "/")
	for i := 1; i < len(parts); i++ {
		parent := strings.Join(parts[:i], "/")
		info, err := root.Lstat(parent)
		if err != nil {
			return mark.Apply(err)
		}
		if !info.IsDir() {
			return transferfault.InvalidSource("not_regular", fmt.Errorf("parent %q must be a directory without symlinks", parent))
		}
	}
	return nil
}
