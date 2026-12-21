package restart

import (
	"errors"
	"strconv"
	"strings"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

// RuntimeRestartReference identifies the original startup before restart is
// requested. It is correlation and a precondition, never a native grant.
type RuntimeRestartReference struct {
	RootID  string                        `json:"root_id"`
	Startup infrastartup.StartupReference `json:"startup"`
}

func (r RuntimeRestartReference) Validate() error {
	return errors.Join(recordid.ValidateRootID(r.RootID), r.Startup.Validate())
}

// FormatRuntimeRestartReference produces the sole public token representation.
func FormatRuntimeRestartReference(reference RuntimeRestartReference) (string, error) {
	if err := reference.Validate(); err != nil {
		return "", err
	}
	startup := reference.Startup
	return strings.Join([]string{"v1", reference.RootID, strconv.FormatUint(startup.Sequence, 10), startup.Epoch, startup.IntentSHA256}, ":"), nil
}

func ParseRuntimeRestartReference(value string) (RuntimeRestartReference, error) {
	// Five canonical fields, including at most 20 decimal uint64 digits.
	if len(value) > 154 {
		return RuntimeRestartReference{}, infraorigin.ErrIdentity
	}
	parts := strings.Split(value, ":")
	if len(parts) != 5 || parts[0] != "v1" {
		return RuntimeRestartReference{}, infraorigin.ErrIdentity
	}
	sequence, err := strconv.ParseUint(parts[2], 10, 64)
	if err != nil || sequence == 0 || strconv.FormatUint(sequence, 10) != parts[2] {
		return RuntimeRestartReference{}, infraorigin.ErrIdentity
	}
	reference := RuntimeRestartReference{RootID: parts[1], Startup: infrastartup.StartupReference{Sequence: sequence, Epoch: parts[3], IntentSHA256: parts[4]}}
	if err = reference.Validate(); err != nil {
		return RuntimeRestartReference{}, infraorigin.ErrIdentity
	}
	return reference, nil
}
