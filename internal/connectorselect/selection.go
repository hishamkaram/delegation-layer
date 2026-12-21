package connectorselect

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/projecttoken"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// TaskSelection guards immutable saved task evidence. It grants no
// admission authority and never resolves or opens the current project path.
// Exactly one project representation is required. An omitted workspace or spec
// adds no constraint; origin and root always match the canonical request.
type TaskSelection struct {
	RootToken           string
	ProjectToken        string
	ProjectSHA256       string
	SpecSHA256          string
	Origin              *taskorigin.GatewayOrigin
	WorkspaceConstraint *taskconnector.WorkspaceConstraint
	DevicePath          *taskconnector.DevicePathConstraint
}

func (s TaskSelection) Validate() error {
	if err := taskdigest.ValidateSHA256(s.RootToken); err != nil {
		return fmt.Errorf("expected root token: %w", err)
	}
	if err := ValidateProject(s.ProjectToken, s.ProjectSHA256); err != nil {
		return err
	}
	if s.Origin == nil {
		return errors.New("saved task selection requires an expected origin")
	}
	if err := taskorigin.ValidateGatewayOrigin(*s.Origin); err != nil {
		return fmt.Errorf("expected origin: %w", err)
	}
	if s.SpecSHA256 != "" {
		if err := taskdigest.ValidateSHA256(s.SpecSHA256); err != nil {
			return fmt.Errorf("expected spec: %w", err)
		}
	}
	if err := s.DevicePath.Validate(); err != nil {
		return err
	}
	if s.DevicePath != nil && s.WorkspaceConstraint != nil {
		return taskfault.ErrIdentityMismatch
	}
	return s.WorkspaceConstraint.Validate()
}

// MatchReceipt compares projections of canonical task.json. ProjectSHA256 is
// SHA256 of the exact opaque Native token bytes, not decoded JSON or path bytes.
func (s TaskSelection) MatchReceipt(receipt Receipt) error {
	if err := s.Validate(); err != nil {
		return err
	}
	if receipt.RootToken != s.RootToken || receipt.Origin != *s.Origin {
		return task.ErrRequestConflict
	}
	if s.ProjectToken != "" && receipt.ProjectToken != s.ProjectToken {
		return task.ErrRequestConflict
	}
	if s.ProjectSHA256 != "" && taskdigest.ComputeSHA256([]byte(receipt.ProjectToken)) != s.ProjectSHA256 {
		return task.ErrRequestConflict
	}
	if s.SpecSHA256 != "" && receipt.SpecSHA256 != s.SpecSHA256 {
		return task.ErrRequestConflict
	}
	return s.matchConstraints(receipt)
}

func (s TaskSelection) matchConstraints(receipt Receipt) error {
	if expected := s.WorkspaceConstraint; expected != nil && (receipt.WorkspaceConstraint == nil || *expected != *receipt.WorkspaceConstraint) {
		return task.ErrRequestConflict
	}
	if expected := s.DevicePath; expected != nil && (receipt.DevicePath == nil || *expected != *receipt.DevicePath) {
		return task.ErrRequestConflict
	}
	return nil
}

// ValidateProject requires exactly one project guard, even for an absent task.
func ValidateProject(token, digest string) error {
	if (token == "") == (digest == "") {
		return errors.New("saved task control requires exactly one expected project token or SHA256")
	}
	if digest != "" {
		if err := taskdigest.ValidateSHA256(digest); err != nil {
			return fmt.Errorf("expected project SHA256: %w", err)
		}
		return nil
	}
	_, err := projecttoken.Parse(token)
	return err
}
