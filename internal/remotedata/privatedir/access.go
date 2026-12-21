package privatedir

import (
	"errors"
	"os"
)

func Open(parent *os.Root, name string, create bool) (*os.Root, error) {
	if create {
		if err := parent.Mkdir(name, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if err = Validate(info); err != nil {
		return nil, err
	}
	if create {
		f, e := parent.Open(".")
		if e != nil {
			return nil, e
		}
		if e = errors.Join(f.Sync(), f.Close()); e != nil {
			return nil, e
		}
	}
	opened, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	f, err := opened.Open(".")
	if err != nil {
		return nil, errors.Join(err, opened.Close())
	}
	actual, statErr := f.Stat()
	err = errors.Join(statErr, f.Close())
	if err == nil {
		err = Validate(actual)
		if err == nil && !os.SameFile(info, actual) {
			err = errors.New("remote data directory was replaced")
		}
	}
	if err != nil {
		return nil, errors.Join(err, opened.Close())
	}
	return opened, nil
}
