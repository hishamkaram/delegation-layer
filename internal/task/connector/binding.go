package connector

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskdirectory "github.com/hishamkaram/delegation-layer/internal/task/directory"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// DevicePathConstraint distinguishes an explicitly authorized account path
// from historical omitted workspace constraints.
type DevicePathConstraint struct {
	Version int `json:"version"`
}

func (d *DevicePathConstraint) Validate() error {
	if d != nil && d.Version != 1 {
		return recordfault.ErrUnsupportedSchema
	}
	return nil
}

func (d *DevicePathConstraint) Clone() *DevicePathConstraint {
	if d == nil {
		return nil
	}
	copy := *d
	return &copy
}

func (d *DevicePathConstraint) Equal(other *DevicePathConstraint) bool {
	if d == nil || other == nil {
		return d == other
	}
	return *d == *other
}

// WorkspaceConstraint identifies a locally approved directory and a selection
// beneath it. Token uses Native's opaque project-token representation.
type WorkspaceConstraint struct {
	Token           string `json:"token"`
	RelativeProject string `json:"relative_project"`
}

func (w *WorkspaceConstraint) Validate() error {
	if w == nil {
		return nil
	}
	if w.Token == "" || len(w.Token) > controlrecord.MaxControlRecordSize || len(w.RelativeProject) > 4096 || !utf8.ValidString(w.RelativeProject) || !fs.ValidPath(w.RelativeProject) || strings.ContainsAny(w.RelativeProject, "\\\x00\r\n") {
		return recordfault.ErrIdentityMismatch
	}
	return nil
}

func (w *WorkspaceConstraint) Clone() *WorkspaceConstraint {
	if w == nil {
		return nil
	}
	copy := *w
	return &copy
}

// ConnectorContext is Native's immutable execution constraint. Gateway-origin
// correlation is separate; local path-bound successors need no Gateway origin.
type ConnectorContext struct {
	RootToken           string                          `json:"root_token"`
	Project             taskdirectory.DirectoryIdentity `json:"project"`
	WorkspaceConstraint *WorkspaceConstraint            `json:"workspace_constraint,omitempty"`
	DevicePath          *DevicePathConstraint           `json:"device_path,omitempty"`
}

// ProjectLaunchContext carries saved authority separately from a transient
// physical observation. It is borrowed for one command start, never persisted.
type ProjectLaunchContext struct {
	Binding  ConnectorContext
	Observed taskdirectory.DirectoryIdentity
}

// Validate checks the optional binding against the caller's origin and saved directory.
func (binding *ConnectorContext) Validate(origin *taskorigin.GatewayOrigin, canonicalCwd string) error {
	if origin == nil && binding == nil {
		return nil
	}
	if binding == nil {
		return errors.New("origin requires connector context")
	}
	if origin != nil {
		if err := taskorigin.ValidateGatewayOrigin(*origin); err != nil {
			return err
		}
	}
	if err := binding.validateDevicePath(); err != nil {
		return err
	}
	if err := binding.Project.Validate(); err != nil {
		return err
	}
	if origin == nil && !binding.Project.IsPath() {
		return errors.New("legacy physical connector context requires origin")
	}
	if err := binding.WorkspaceConstraint.Validate(); err != nil {
		return err
	}
	if err := taskdigest.ValidateSHA256(binding.RootToken); err != nil {
		return fmt.Errorf("root token: %w", err)
	}
	if binding.Project.Path != canonicalCwd {
		return recordfault.ErrIdentityMismatch
	}
	return nil
}

func (binding ConnectorContext) validateDevicePath() error {
	if err := binding.DevicePath.Validate(); err != nil {
		return err
	}
	if binding.DevicePath != nil && (binding.WorkspaceConstraint != nil || !binding.Project.IsPath()) {
		return recordfault.ErrIdentityMismatch
	}
	if binding.Project.Kind == taskdirectory.BytePathDirectoryBinding && binding.DevicePath == nil {
		return recordfault.ErrIdentityMismatch
	}
	return nil
}

func (binding *ConnectorContext) Clone() *ConnectorContext {
	if binding == nil {
		return nil
	}
	copy := *binding
	copy.WorkspaceConstraint = binding.WorkspaceConstraint.Clone()
	copy.DevicePath = binding.DevicePath.Clone()
	return &copy
}
