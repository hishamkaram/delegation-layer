package runnerpath

import (
	"path/filepath"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
)

// Selection is resolved once by the installation resolver. Native aliases in
// os.Executable are compared through the same path domain before assumption.
func Validate(current, selected string) error {
	actual, err := filepath.EvalSymlinks(current)
	if err != nil {
		return err
	}
	accepted, err := filepath.EvalSymlinks(selected)
	if err != nil {
		return err
	}
	if actual != accepted {
		return infraorigin.ErrIdentity
	}
	return nil
}
