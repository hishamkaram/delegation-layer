package worktrees

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitobject"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitoutput"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitpath"
)

type Inventory []worktreeInventoryEntry

type Registration struct {
	head   string
	locked bool
}

type worktreeInventoryEntry struct {
	path         string
	registration Registration
}

func Parse(reader io.Reader) (Inventory, error) {
	if reader == nil {
		return nil, errors.New("nil Git worktree output")
	}
	registrations := make([]worktreeInventoryEntry, 0)
	var currentPath string
	var current Registration
	sawWorktree := false
	flush := func() {
		if currentPath == "" {
			return
		}
		registrations = append(registrations, worktreeInventoryEntry{path: currentPath, registration: current})
		currentPath = ""
		current = Registration{}
	}
	buffered := bufio.NewReader(reader)
	for {
		record, readErr := gitoutput.ReadNUL(buffered)
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return nil, readErr
		}
		if len(record) == 0 {
			continue
		}
		recordText := string(record)
		attribute, value, _ := strings.Cut(recordText, " ")
		switch attribute {
		case "worktree":
			flush()
			if !filepath.IsAbs(value) {
				return nil, fmt.Errorf("%w: registered worktree path is not absolute", gitrepo.ErrIdentityMismatch)
			}
			currentPath = value
			sawWorktree = true
		case "HEAD":
			current.head = value
		case "locked":
			current.locked = true
		}
	}
	flush()
	if !sawWorktree || len(registrations) == 0 {
		return nil, errors.New("malformed Git worktree registration output")
	}
	return registrations, nil
}

func Match(registrations Inventory, target string) (Registration, bool, error) {
	var matched Registration
	found := false
	for _, registration := range registrations {
		path := registration.path
		if path != target {
			var err error
			path, err = gitpath.Registered(path)
			if err != nil {
				return Registration{}, false, fmt.Errorf("resolve registered worktree path: %w", errors.Join(gitrepo.ErrIdentityMismatch, err))
			}
		}
		if path != target {
			continue
		}
		if found {
			return Registration{}, false, fmt.Errorf("%w: managed checkout has ambiguous Git registrations", gitrepo.ErrIdentityMismatch)
		}
		matched, found = registration.registration, true
	}
	return matched, found, nil
}

func (registration Registration) ValidateInitial(base string) error {
	if !registration.locked {
		return fmt.Errorf("%w: provisioned checkout is not locked", gitrepo.ErrIdentityMismatch)
	}
	if !strings.EqualFold(registration.head, base) {
		return fmt.Errorf("%w: registered checkout HEAD is %s, want %s", gitrepo.ErrIdentityMismatch, registration.head, base)
	}
	return nil
}

func (registration Registration) ValidateHead(format string) error {
	if registration.head == "" {
		return fmt.Errorf("%w: registered checkout HEAD is missing", gitrepo.ErrIdentityMismatch)
	}
	if err := gitobject.ValidateOID(registration.head, format); err != nil {
		return fmt.Errorf("invalid registered checkout HEAD: %w", err)
	}
	return nil
}

func (registration Registration) Locked() bool { return registration.locked }
