package refpin

import (
	"errors"
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/ownedref"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/refinventory"
)

func Before(existing, objectID, operation string, observeErr error) (create bool, err error) {
	switch {
	case observeErr == nil:
		return false, compare(existing, objectID, operation, nil)
	case !errors.Is(observeErr, refinventory.ErrAbsent):
		return false, fmt.Errorf("%s: %w", operation, observeErr)
	}
	return true, nil
}

func Recover(actual, objectID, operation string, inspectErr, err error) error {
	switch {
	case inspectErr == nil:
		return compare(actual, objectID, operation, err)
	case errors.Is(inspectErr, refinventory.ErrAbsent):
		return fmt.Errorf("%s: %w", operation, err)
	default:
		return errors.Join(ownedref.ErrRefUnreadable, fmt.Errorf("%s: %w", operation, err), inspectErr)
	}
}

func compare(actual, expected, operation string, writeErr error) error {
	if strings.EqualFold(actual, expected) {
		return nil
	}
	return errors.Join(
		ownedref.ErrRefConflict,
		fmt.Errorf("%s: existing Git ref points at %s, want %s", operation, actual, expected),
		writeErr,
	)
}

func Verify(actual, expected string) error {
	if !strings.EqualFold(actual, expected) {
		return fmt.Errorf("%w: Git ref points at %s, want %s", gitrepo.ErrIdentityMismatch, actual, expected)
	}
	return nil
}
