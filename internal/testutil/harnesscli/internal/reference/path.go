package reference

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/boundedio"
	"github.com/hishamkaram/delegation-layer/internal/config"

	"golang.org/x/sys/unix"
)

var errInvalidHarnessReference = errors.New("invalid supervisor harness reference")

func Executable(path string) (string, error) {
	if path == "" {
		var err error
		path, err = os.Executable()
		if err != nil {
			return "", fmt.Errorf("resolving supervisor executable: %w", err)
		}
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("supervisor executable must be absolute: %w", errInvalidHarnessReference)
	}
	clean := filepath.Clean(path)
	resolved, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return "", fmt.Errorf("resolving supervisor executable: %w", err)
	}
	if filepath.Clean(resolved) != clean {
		return "", fmt.Errorf("supervisor executable must be canonical: %w", errInvalidHarnessReference)
	}
	info, err := os.Stat(clean)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return "", fmt.Errorf("supervisor executable is not executable: %w", errInvalidHarnessReference)
	}
	return clean, nil
}

func CleanAbsolute(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return fmt.Errorf("supervisor fixture path must be clean and absolute: %w", errInvalidHarnessReference)
	}
	return nil
}

func ValidateEventsDirectory(path string) error {
	if err := CleanAbsolute(path); err != nil {
		return err
	}
	canonical, err := config.CanonicalizePath(path)
	if err != nil {
		return fmt.Errorf("resolving supervisor events directory: %w", err)
	}
	if canonical != path {
		return fmt.Errorf("supervisor events directory must be canonical: %w", errInvalidHarnessReference)
	}
	for current := path; ; current = filepath.Dir(current) {
		info, statErr := os.Lstat(current)
		if statErr == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("supervisor events directory contains a symlink: %w", errInvalidHarnessReference)
			}
			if !info.IsDir() {
				return fmt.Errorf("supervisor events directory component is not a directory: %w", errInvalidHarnessReference)
			}
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return fmt.Errorf("checking supervisor events directory: %w", statErr)
		}
		parent := filepath.Dir(current)
		if parent == current {
			return nil
		}
	}
}

func ReadRegular(path string, limit int64) (data []byte, err error) {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("opening supervisor fixture file: %w", err)
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("supervisor fixture file must be regular: %w", errInvalidHarnessReference)
	}
	return boundedio.ReadBounded(f, limit)
}

func CanonicalFile(path string) (string, error) {
	if err := CleanAbsolute(path); err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if filepath.Clean(resolved) != path {
		return "", fmt.Errorf("supervisor path must be canonical: %w", errInvalidHarnessReference)
	}
	return path, nil
}

func ReadSettings(path string, limit int64) ([]byte, error) {
	if err := CleanAbsolute(path); err != nil {
		return nil, err
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, fmt.Errorf("resolving supervisor fixture config: %w", err)
	}
	if filepath.Clean(resolved) != path {
		return nil, fmt.Errorf("supervisor fixture config must be canonical: %w", errInvalidHarnessReference)
	}
	return ReadRegular(path, limit)
}
