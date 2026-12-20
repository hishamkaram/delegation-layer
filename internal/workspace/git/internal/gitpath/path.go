package gitpath

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
)

func Directory(path string) (string, error) {
	if path == "" || strings.ContainsRune(path, '\x00') {
		return "", errors.Join(gitrepo.ErrInvalidGitContext, errors.New("invalid directory path"))
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("make directory path absolute: %w", err)
	}
	canonical, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("resolve directory path: %w", err)
	}
	info, err := os.Stat(canonical)
	if err != nil {
		return "", fmt.Errorf("stat directory path: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%w: %s is not a directory", gitrepo.ErrInvalidGitContext, canonical)
	}
	return filepath.Clean(canonical), nil
}

func CreatePath(path string) (string, error) {
	canonical, err := Canonical(path, "checkout path")
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(canonical); err == nil {
		return "", fmt.Errorf("%w: checkout path already exists", gitrepo.ErrInvalidGitContext)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("inspect checkout path: %w", err)
	}
	return filepath.Clean(canonical), nil
}

func Canonical(path, label string) (string, error) {
	if path == "" || strings.ContainsRune(path, '\x00') {
		return "", fmt.Errorf("%w: invalid %s", gitrepo.ErrInvalidGitContext, label)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("make %s absolute: %w", label, err)
	}
	parent, err := Directory(filepath.Dir(abs))
	if err != nil {
		return "", fmt.Errorf("validate %s parent: %w", label, err)
	}
	return filepath.Clean(filepath.Join(parent, filepath.Base(abs))), nil
}

func ResolveDirectory(value, base string) (string, error) {
	path := value
	if !filepath.IsAbs(path) {
		path = filepath.Join(base, path)
	}
	return Directory(path)
}

func Relative(root, cwd string) (string, error) {
	relative, err := filepath.Rel(root, cwd)
	if err != nil {
		return "", fmt.Errorf("compute source relative cwd: %w", err)
	}
	if relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return "", fmt.Errorf("%w: source cwd is outside Git root", gitrepo.ErrIdentityMismatch)
	}
	if relative == "." {
		return ".", nil
	}
	return filepath.ToSlash(relative), nil
}

func AllowMissing(path, label string) (string, error) {
	return canonicalPathWithMissingSuffix(path, label, Directory)
}

func canonicalPathWithMissingSuffix(path, label string, resolveExisting func(string) (string, error)) (string, error) {
	if path == "" || strings.ContainsRune(path, '\x00') {
		return "", fmt.Errorf("%w: invalid %s", gitrepo.ErrInvalidGitContext, label)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("make %s absolute: %w", label, err)
	}
	current, missing, err := existingPathPrefix(filepath.Clean(abs), label)
	if err != nil {
		return "", err
	}
	resolved, err := resolveExisting(current)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", label, err)
	}
	for index := len(missing) - 1; index >= 0; index-- {
		resolved = filepath.Join(resolved, missing[index])
	}
	return filepath.Clean(resolved), nil
}

func existingPathPrefix(current, label string) (string, []string, error) {
	missing := make([]string, 0, 4)
	for {
		_, statErr := os.Lstat(current)
		if statErr == nil {
			return current, missing, nil
		}
		if !errors.Is(statErr, os.ErrNotExist) {
			return "", nil, fmt.Errorf("inspect %s: %w", label, statErr)
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", nil, fmt.Errorf("%w: no existing parent for %s", gitrepo.ErrInvalidGitContext, label)
		}
		missing = append(missing, filepath.Base(current))
		current = parent
	}
}

func Registered(path string) (string, error) {
	return canonicalPathWithMissingSuffix(path, "registered worktree path", filepath.EvalSymlinks)
}
