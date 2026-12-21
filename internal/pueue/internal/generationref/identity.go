package generationref

import (
	"errors"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func Validate(ref supervisorref.SupervisorRef) error {
	if err := supervisorref.ValidateFreshSupervisorRef(ref); err != nil {
		return err
	}
	if ref.ExecutableIdentity == execidentity.ExecutableIdentityInstalledPathV1 {
		return nil
	}
	if (ref.DaemonExecutable == "") != (ref.DaemonSHA256 == "") {
		return errors.New("incomplete saved private supervisor daemon identity")
	}
	if ref.DaemonExecutable != "" {
		return taskdigest.ValidateSHA256(ref.DaemonSHA256)
	}
	return nil
}

// Matches compares every persisted field of a supervisor
// generation. Logical identity is intentionally weaker and is used only for
// live adoption after the current generation or migration history has proved
// that the saved task belongs to it.
func Matches(left, right supervisorref.SupervisorRef) bool {
	return left == right
}

func ValidateSaved(saved supervisorref.SupervisorRef) error {
	if err := Validate(saved); err != nil {
		return err
	}
	if saved.ClientExecutable == "" {
		return errors.New("saved supervisor client executable is unavailable")
	}
	return nil
}
