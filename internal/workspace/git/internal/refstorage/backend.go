package refstorage

import (
	"errors"
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/ownedref"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitresult"
)

// Backend is a repository's proven ref backend.
type Backend int

const (
	Files Backend = iota + 1
	Reftable
)

var (
	ErrLegacyUnprovable = errors.New("git ref storage is not provably the files backend")
	ErrUnprovable       = errors.New("git ref storage backend is not provable")
)

// Override reports an inherited variable, set to any value,
// that may select another ref backend than the repository configuration.
func Override(environment []string) (string, bool) {
	for _, entry := range environment {
		key, _, _ := strings.Cut(entry, "=")
		if key == "GIT_REFERENCE_BACKEND" || key == "GIT_REF_STORAGE_FORMAT" {
			return key, true
		}
	}
	return "", false
}

// Classify reads only the common directory's own configuration
// file; merged configuration could mask its ref storage, and an explicit file
// does not follow includes. A clean unset value or exactly one plain files
// value is files, exactly one plain reftable value is reftable; any other
// value, count, diagnostic, or fault is unprovable.
func Classify(stdout, stderr []byte, runErr error) (Backend, error) {
	switch {
	case runErr == nil && string(stdout) == "files\n" && len(stderr) == 0:
		return Files, nil
	case runErr == nil && string(stdout) == "reftable\n" && len(stderr) == 0:
		return Reftable, nil
	case runErr != nil && gitresult.ExitedOnlyWith(runErr, 1) && len(stdout) == 0 && len(stderr) == 0:
		return Files, nil
	case runErr == nil:
		return 0, fmt.Errorf("%w: extensions.refStorage is %q", ErrUnprovable, gitresult.TrimNewline(string(stdout)))
	default:
		return 0, fmt.Errorf("%w: %w", ErrUnprovable, gitresult.WithStderr(runErr, stderr))
	}
}

func LegacyUnprovable(cause error) error {
	return errors.Join(
		ownedref.ErrRefUnreadable,
		fmt.Errorf("%w: native symref-verify is unavailable for ref absence verification", ErrLegacyUnprovable),
		cause,
	)
}
