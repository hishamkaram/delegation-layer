package launch

import (
	"fmt"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskenv "github.com/hishamkaram/delegation-layer/internal/task/environment"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// LaunchContext is an immutable snapshot selected by trusted supervisor
// composition. The target journal owns its create-once, content-addressed
// record; the intent binds that exact digest. This is consequential launch
// data, including the selected installed client path. It grants no birth-chain
// or native Start authority.
// Capture and consumers clone the environments; values never belong in errors.
type LaunchContext struct {
	Protocol               int      `json:"protocol"`
	Root                   string   `json:"root"`
	RootID                 string   `json:"root_id"`
	OS                     string   `json:"os"`
	SupervisorExecutable   string   `json:"supervisor_executable"`
	ControlEnvironment     []string `json:"control_environment"`
	MaintenanceEnvironment []string `json:"maintenance_environment"`
}

func (c LaunchContext) Clone() LaunchContext {
	c.ControlEnvironment = slices.Clone(c.ControlEnvironment)
	c.MaintenanceEnvironment = slices.Clone(c.MaintenanceEnvironment)
	return c
}

func (c LaunchContext) Validate() error {
	if c.Protocol != infraprotocol.RecordProtocolVersion || (c.OS != "linux" && c.OS != "darwin") {
		return infraorigin.ErrIdentity
	}
	if !infraprotocol.CleanAbsolutePath(c.SupervisorExecutable) {
		return fmt.Errorf("%w: installed supervisor client selection is required", infraorigin.ErrIdentity)
	}
	if _, err := infraorigin.NewOrigin(c.Root, c.RootID); err != nil {
		return err
	}
	for _, environment := range [][]string{c.ControlEnvironment, c.MaintenanceEnvironment} {
		if environment == nil {
			return fmt.Errorf("%w: invalid explicit infrastructure environment", infraorigin.ErrIdentity)
		}
		if _, err := environmentBytes(environment); err != nil {
			return err
		}
		if err := taskenv.ValidateEnvironment(environment); err != nil {
			return prooferr.Classify(infraorigin.ErrIdentity, redactedContextReadError{cause: err})
		}
	}

	return nil
}

func (c LaunchContext) Digest() (string, error) {
	manifest, _, err := EncodeLaunchContext(c)
	if err != nil {
		return "", err
	}
	return infraprotocol.Digest(controlrecord.MarshalCanonical(manifest))
}

// LaunchContextReference uses the content digest as its sole identity. Storage
// derives a bounded context-<digest prefix>.json name and checks the full digest;
// callers cannot supply another path. A prefix collision fails byte verification.
type LaunchContextReference struct {
	SHA256 string `json:"sha256"`
}

func (r LaunchContextReference) Validate() error {
	if taskdigest.ValidateSHA256(r.SHA256) != nil {
		return infraorigin.ErrIdentity
	}
	return nil
}

func (r LaunchContextReference) ValidateContext(c LaunchContext, root, rootID string) error {
	if err := r.Validate(); err != nil {
		return err
	}
	digest, err := c.Digest()
	if err != nil {
		return err
	}
	if digest != r.SHA256 || c.Root != root || c.RootID != rootID {
		return fmt.Errorf("%w: infrastructure launch context changed", infraorigin.ErrIdentity)
	}
	return nil
}
