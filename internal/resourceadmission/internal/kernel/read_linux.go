//go:build linux

package kernel

import (
	"errors"
	"io/fs"
	"path"

	"github.com/hishamkaram/delegation-layer/internal/boundedio"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/cgroup"
)

// Reason maps a read failure to a stable reason without exposing its text.
func Reason(err error) resourceadmission.Reason {
	if errors.Is(err, cgroup.ErrMalformed) {
		return resourceadmission.ReasonMalformed
	}
	return resourceadmission.ReasonUnreadable
}

// MaxMetadataBytes is the 1 MiB engineering per-file read budget for kernel
// metadata. Larger metadata is read as unknown and produces a warning.
const MaxMetadataBytes = 1 << 20

// Text returns a file's text, read-only and bounded by MaxMetadataBytes.
// present is false only when Open reports the file absent, which is how a
// disabled controller shows. A read, overflow or close fault is an error and
// no partial text is returned, so truncated data is never parsed.
func Text(fsys fs.FS, name string) (text string, present bool, err error) {
	f, err := fsys.Open(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", false, nil
	case err != nil:
		return "", false, err
	}
	data, readErr := boundedio.ReadBounded(f, MaxMetadataBytes)
	if err = errors.Join(readErr, f.Close()); err != nil {
		return "", true, err
	}
	return string(data), true, nil
}

func Uint(fsys fs.FS, dir, name string) (uint64, error) {
	text, present, err := Text(fsys, path.Join(dir, name))
	switch {
	case err != nil:
		return 0, err
	case !present:
		return 0, fs.ErrNotExist
	}
	return cgroup.ParseUint(text)
}

func Keyed(fsys fs.FS, dir, name, key string) (uint64, error) {
	text, present, err := Text(fsys, path.Join(dir, name))
	switch {
	case err != nil:
		return 0, err
	case !present:
		return 0, fs.ErrNotExist
	}
	return cgroup.KeyedValue(text, key)
}
