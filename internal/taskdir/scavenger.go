package taskdir

import (
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/stagename"
)

func (s *Store) Scavenge() (cleaned int, resultErr error) {
	if err := s.maintLock.LockEXNonblocking(); err != nil {
		return 0, err
	}
	defer func() { resultErr = errors.Join(resultErr, s.maintLock.Unlock()) }()
	return s.scavengeDirectory(s.Root)
}

func (s *Store) scavengeDirectory(path string) (int, error) {
	dir, err := s.openDir(path)
	if err != nil {
		return 0, err
	}
	entries, err := dir.ReadDir(-1)
	err = errors.Join(err, dir.Close())
	if err != nil {
		return 0, err
	}
	cleaned := 0
	for _, entry := range entries {
		name := filepath.Join(path, entry.Name())
		if entry.IsDir() {
			count, e := s.scavengeDirectory(name)
			cleaned += count
			if e != nil {
				return cleaned, e
			}
			continue
		}
		if !stagename.Recognized(entry.Name()) {
			continue
		}
		if _, e := s.exists(name); e != nil {
			return cleaned, e
		}
		closeErr, unlinkErr := s.unlink(name)
		if unlinkErr != nil {
			return cleaned, errors.Join(unlinkErr, closeErr)
		}
		if barrierErr := s.barrierDir(path); barrierErr != nil {
			return cleaned, errors.Join(barrierErr, closeErr)
		}
		cleaned++
		if closeErr != nil {
			return cleaned, closeErr
		}
	}
	return cleaned, nil
}
