package checkoutpath

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitpath"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitresult"
)

func ReadBacklink(workdir, adminDir string) (string, error) {
	gitPath := filepath.Join(workdir, ".git")
	info, err := os.Lstat(gitPath)
	if err != nil {
		return "", errors.Join(gitrepo.ErrIdentityMismatch, fmt.Errorf("read checkout .git backlink: %w", err))
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return "", fmt.Errorf("%w: managed checkout .git backlink is not a regular file", gitrepo.ErrIdentityMismatch)
	}
	data, err := os.ReadFile(gitPath)
	if err != nil {
		return "", errors.Join(gitrepo.ErrIdentityMismatch, fmt.Errorf("read checkout .git backlink: %w", err))
	}
	line := gitresult.TrimNewline(string(data))
	if !strings.HasPrefix(line, "gitdir: ") || strings.ContainsAny(line[len("gitdir: "):], "\r\n") {
		return "", fmt.Errorf("%w: malformed checkout .git backlink", gitrepo.ErrIdentityMismatch)
	}
	target := line[len("gitdir: "):]
	if target == "" || strings.ContainsRune(target, '\x00') {
		return "", fmt.Errorf("%w: empty checkout .git backlink", gitrepo.ErrIdentityMismatch)
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(gitPath), target)
	}
	canonical, err := gitpath.Directory(target)
	if err != nil {
		return "", errors.Join(gitrepo.ErrIdentityMismatch, fmt.Errorf("resolve checkout .git backlink: %w", err))
	}
	if canonical != adminDir {
		return "", fmt.Errorf("%w: checkout backlink points to %s, want %s", gitrepo.ErrIdentityMismatch, canonical, adminDir)
	}
	return canonical, nil
}

func ValidateTarget(checkoutRoot, adminDir string) error {
	gitdirPath := filepath.Join(adminDir, "gitdir")
	target, err := readCanonicalRegularFileValue(gitdirPath, "admin gitdir backlink")
	if err != nil {
		return errors.Join(gitrepo.ErrIdentityMismatch, err)
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(adminDir, target)
	}
	canonicalTarget, err := canonicalRegularFile(target, "admin gitdir backlink target")
	if err != nil {
		return errors.Join(gitrepo.ErrIdentityMismatch, err)
	}
	expected, err := canonicalRegularFile(filepath.Join(checkoutRoot, ".git"), "checkout .git backlink")
	if err != nil {
		return errors.Join(gitrepo.ErrIdentityMismatch, err)
	}
	if canonicalTarget != expected {
		return fmt.Errorf("%w: admin gitdir backlink points to %s, want %s", gitrepo.ErrIdentityMismatch, canonicalTarget, expected)
	}
	return nil
}

func readCanonicalRegularFileValue(path, label string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", label, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return "", fmt.Errorf("%w: %s is not a regular file", gitrepo.ErrIdentityMismatch, label)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", label, err)
	}
	value := gitresult.TrimNewline(string(data))
	if value == "" || strings.ContainsAny(value, "\x00\r\n") {
		return "", fmt.Errorf("%w: malformed %s", gitrepo.ErrIdentityMismatch, label)
	}
	return value, nil
}

func canonicalRegularFile(path, label string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", label, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return "", fmt.Errorf("%w: %s is not a regular file", gitrepo.ErrIdentityMismatch, label)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("make %s absolute: %w", label, err)
	}
	parent, err := gitpath.Directory(filepath.Dir(abs))
	if err != nil {
		return "", fmt.Errorf("resolve %s parent: %w", label, err)
	}
	return filepath.Clean(filepath.Join(parent, filepath.Base(abs))), nil
}
