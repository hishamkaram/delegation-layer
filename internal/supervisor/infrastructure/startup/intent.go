package startup

import (
	"errors"
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"

	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

// These comparable record values contain no shared mutable collections. The
// target journal owns their immutable publication. Validation establishes shape
// and consistency, never executable provenance, root pins or native authority.
type StartupKind string

const (
	StartupRootOwner StartupKind = "root-owner"
)

// Artifacts is the fixed installed-role selection accepted for this birth.
// The trusted producer selects these paths; RPC callers cannot choose a runner
// or arbitrary argv. File metadata and required behavior are checked at I/O edges.
type Artifacts struct {
	Runner string `json:"runner"`
}

func (a Artifacts) Validate() error {
	if !infraprotocol.CleanAbsolutePath(a.Runner) {
		return fmt.Errorf("%w: invalid installed startup runner", infraorigin.ErrIdentity)
	}
	return nil
}

// StartupInputs records the accepted operation identity. Pending callers join
// by matching the launch context and initial operation, not this entire digest.
// The intent owns the observation deadline and artifact and context selection.
type StartupInputs struct {
	Kind            StartupKind                        `json:"kind"`
	Initial         InitialOperation                   `json:"initial_operation,omitzero"`
	RuntimeProducer ProducerKind                       `json:"runtime_producer,omitzero"`
	Root            string                             `json:"root"`
	RootID          string                             `json:"root_id"`
	BootID          string                             `json:"boot_id"`
	RootDevice      uint64                             `json:"root_device"`
	RootInode       uint64                             `json:"root_inode"`
	Artifacts       Artifacts                          `json:"artifacts"`
	Context         infralaunch.LaunchContextReference `json:"launch_context"`
}

func (i StartupInputs) Validate() error {
	if i.Initial.RequiresOutsideProducer() {
		if i.RuntimeProducer != ProducerOutside {
			return infraorigin.ErrIdentity
		}
	} else if i.RuntimeProducer != "" {
		return infraorigin.ErrIdentity
	}
	if _, err := infraorigin.NewOrigin(i.Root, i.RootID); err != nil {
		return err
	}
	if i.RootInode == 0 || bootid.Compare(i.BootID, i.BootID) != bootid.Same {
		return fmt.Errorf("%w: startup requires stable boot and directory identities", infraorigin.ErrIdentity)
	}
	switch i.Kind {
	case StartupRootOwner:
		return errors.Join(i.Artifacts.Validate(), i.Context.Validate(), i.Initial.Validate(i.RootID))
	default:
		return fmt.Errorf("%w: unknown startup operation", infraorigin.ErrIdentity)
	}
}

func (i StartupInputs) Digest() (string, error) {
	if err := i.Validate(); err != nil {
		return "", err
	}
	return infraprotocol.Digest(controlrecord.MarshalCanonical(i))
}

// StartupIntent fixes one attempt before native Start. Epoch is also its unique
// startup ID; Sequence orders historical attempts without a mutable head. The
// original deadline is never changed by observation, retries or assumption.
type StartupIntent struct {
	Protocol     int           `json:"protocol"`
	Sequence     uint64        `json:"sequence"`
	Epoch        string        `json:"epoch"`
	Inputs       StartupInputs `json:"inputs"`
	InputsSHA256 string        `json:"inputs_sha256"`
	AcceptedAt   string        `json:"accepted_at"`
	Deadline     string        `json:"deadline"`
}

func (i StartupIntent) Validate() error {
	if i.Sequence == 0 || recordid.ValidateTaskID(i.Epoch) != nil {
		return infraorigin.ErrIdentity
	}
	if i.Protocol != infraprotocol.RecordProtocolVersion {
		return fmt.Errorf("%w: unsupported startup record protocol %d", infraorigin.ErrIdentity, i.Protocol)
	}
	digest, err := i.Inputs.Digest()
	if err != nil {
		return err
	}
	if digest != i.InputsSHA256 {
		return fmt.Errorf("%w: startup inputs changed", infraorigin.ErrIdentity)
	}
	accepted, acceptedErr := infraprotocol.CanonicalStartupTime(i.AcceptedAt)
	deadline, deadlineErr := infraprotocol.CanonicalStartupTime(i.Deadline)
	if acceptedErr != nil || deadlineErr != nil || !deadline.After(accepted) {
		return prooferr.Classify(infraorigin.ErrIdentity, acceptedErr, deadlineErr)
	}
	return nil
}

func (i StartupIntent) Expired(now time.Time) (bool, error) {
	if err := i.Validate(); err != nil {
		return false, err
	}
	deadline, err := infraprotocol.CanonicalStartupTime(i.Deadline)
	return !now.Before(deadline), err
}

func (i StartupIntent) Digest() (string, error) {
	if err := i.Validate(); err != nil {
		return "", err
	}
	return infraprotocol.Digest(controlrecord.MarshalCanonical(i))
}
