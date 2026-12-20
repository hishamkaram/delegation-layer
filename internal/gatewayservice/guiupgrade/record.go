// Package guiupgrade owns the identity, response and retained intent of a GUI upgrade.
package guiupgrade

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	sourceconflict "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/sourceconflict"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
)

var (
	ErrUnknown = errors.New("gateway GUI upgrade invocation requires observation")
	ErrRecord  = errors.New("gateway GUI upgrade private record is invalid")
)

// NotStartedError reports a positively observed preclaim job exit.
// It proves no upgrade effects, not closure of arbitrary shim descendants.
type NotStartedError struct{ ExitCode int }

func (*NotStartedError) Error() string {
	return "gateway GUI upgrade job exited before claim"
}

type NotStartedProof struct {
	Invocation string `json:"invocation"`
	ExitCode   int    `json:"exit_code"`
}

func (p NotStartedProof) Validate(request Request) error {
	if p.Invocation != request.Invocation || p.ExitCode < 1 || p.ExitCode > 255 {
		return ErrRecord
	}
	return nil
}

// Source is an immutable comparison with SDK-owned saved selection.
// It grants no authority to change that selection or the Native root.
type Source struct {
	Executable string `json:"executable"`
	Root       string `json:"root"`
	Context    string `json:"context"`
}

// Request describes exactly one finite accepted maintenance call.
// Neither argv, provider options nor captured invocation authority are data.
type Request struct {
	Version              int       `json:"version"`
	Invocation           string    `json:"invocation"`
	Profile              string    `json:"profile"`
	Executable           string    `json:"executable"`
	Root                 string    `json:"root"`
	ExpectedRoot         string    `json:"expected_root"`
	SavedSource          Source    `json:"saved_source"`
	ExpectedOperation    string    `json:"expected_operation,omitempty"`
	NoNewNativeOperation bool      `json:"no_new_native_operation,omitempty"`
	RuntimePATH          string    `json:"runtime_path"`
	PATHSource           string    `json:"path_source"`
	Accepted             bool      `json:"accepted"`
	Deadline             time.Time `json:"deadline"`
}

// Result transports only the bounded existing public response and
// actual exit status. Operation/phase are references to Native evidence.
type Result struct {
	Version     int             `json:"version"`
	Invocation  string          `json:"invocation"`
	ExitCode    int             `json:"exit_code"`
	Response    json.RawMessage `json:"response"`
	OperationID string          `json:"operation_id,omitempty"`
	Phase       string          `json:"phase,omitempty"`
	Pending     bool            `json:"pending"`
}

func (r Request) validateScope() error {
	if r.Version != 1 || !InvocationID(r.Invocation) || !r.Accepted || r.Deadline.IsZero() {
		return ErrRecord
	}
	if r.ExpectedRoot == "" || r.SavedSource.Context != r.ExpectedRoot || r.SavedSource.Root != r.Root {
		return ErrRecord
	}
	if r.NoNewNativeOperation && r.ExpectedOperation != "" {
		return ErrRecord
	}
	return nil
}

func (r Request) Validate() error {
	if err := r.validateScope(); err != nil {
		return err
	}
	for _, path := range []string{r.Profile, r.Executable, r.Root, r.SavedSource.Executable} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || !servicedef.ValidText(path) {
			return ErrRecord
		}
	}
	if !utf8.ValidString(r.ExpectedRoot) || strings.IndexByte(r.ExpectedRoot, 0) >= 0 || !servicedef.ValidPath(r.RuntimePATH) {
		return ErrRecord
	}
	switch r.PATHSource {
	case "existing_definition", "invoking_user", "prior_receipt":
		return nil
	default:
		return ErrRecord
	}
}

func InvocationID(value string) bool {
	if len(value) != 32 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil && strings.ToLower(value) == value
}

type PublicSupervisor struct {
	OperationID   string `json:"operation_id"`
	Phase         string `json:"phase"`
	Pending       bool   `json:"pending"`
	HandoffNeeded bool   `json:"handoff_needed"`
}

type Progress struct {
	InvocationObservation *json.RawMessage `json:"invocation_observation,omitempty"`
	Phase                 string           `json:"phase"`
	Native                struct {
		RootContextMatches   bool `json:"root_context_matches"`
		CapabilitiesVerified bool `json:"capabilities_verified"`
	} `json:"native"`
	Supervisor PublicSupervisor `json:"supervisor"`
}

type PublicResult struct {
	SchemaVersion  int                                  `json:"schema_version"`
	Command        string                               `json:"command"`
	Action         string                               `json:"action"`
	Profile        string                               `json:"profile"`
	Failure        string                               `json:"failure"`
	NextAction     string                               `json:"next_action"`
	SourceConflict *sourceconflict.SourceConflictDetail `json:"source_conflict"`
	Upgrade        *Progress                            `json:"upgrade"`
}

func (r Result) PublicUpgrade() (PublicResult, error) {
	var value PublicResult
	err := json.Unmarshal(r.Response, &value)
	if err != nil {
		return value, err
	}
	if value.Upgrade != nil && value.Upgrade.InvocationObservation != nil {
		return value, ErrRecord
	}
	return value, ValidateSourceConflict(value.SourceConflict, value.Failure, value.NextAction, r.ExitCode)
}

// ValidateResponseMetadata applies the owner metadata rules at transport consumers.
// Accepted child results cannot contain observations reserved for passive preview.
// Request identity, envelope and transition validation retain their own boundaries.
func (r Result) ValidateResponseMetadata() error {
	_, err := r.PublicUpgrade()
	if err != nil {
		return errors.Join(ErrRecord, err)
	}
	return nil
}

func (r Result) Validate(request Request) error {
	if err := r.validateEnvelope(request); err != nil {
		return err
	}
	value, err := r.PublicUpgrade()
	if err != nil {
		return errors.Join(ErrRecord, err)
	}
	if value.SchemaVersion != 1 || value.Command != "gateway" || value.Action != "upgrade" || value.Profile != request.Profile {
		return ErrRecord
	}
	if !r.matchesGUITransition(value.Upgrade) {
		return ErrRecord
	}
	if _, err := r.normalMaintenancePending(request, value); err != nil {
		return err
	}
	return r.validateGUIResultIntent(request, value.Failure)
}

// This is retained normal maintenance authority, not proof of no effects and
// not an exact operation. Only the next explicit invocation may resume it.
func (r Result) normalMaintenancePending(previous Request, value PublicResult) (bool, error) {
	progress := value.Upgrade
	if progress == nil || progress.Phase != "supervisor_maintenance_pending" {
		return false, nil
	}
	if previous.ExpectedOperation != "" || previous.NoNewNativeOperation {
		return false, ErrRecord
	}
	if !r.emptyMaintenancePending(value.Failure) || progress.Supervisor != (PublicSupervisor{}) || progress.Native.RootContextMatches || progress.Native.CapabilitiesVerified {
		return false, ErrRecord
	}
	return true, nil
}

func (r Result) emptyMaintenancePending(failure string) bool {
	return r.ExitCode == 3 && failure == "gateway_upgrade_pending" && r.OperationID == "" && r.Phase == "" && !r.Pending
}

func (r Result) validateEnvelope(request Request) error {
	if r.Version != 1 || r.Invocation != request.Invocation || r.ExitCode < 0 || r.ExitCode > 255 || len(r.Response) == 0 || len(r.Response) > controlrecord.MaxControlRecordSize || r.Pending && r.OperationID == "" {
		return ErrRecord
	}
	return nil
}

func (r Result) matchesGUITransition(value *Progress) bool {
	if value == nil {
		return r.OperationID == "" && r.Phase == "" && !r.Pending
	}
	return value.Supervisor.OperationID == r.OperationID && value.Supervisor.Phase == r.Phase && value.Supervisor.Pending == r.Pending
}

func (r Result) validateGUIResultIntent(request Request, failure string) error {
	if request.ExpectedOperation != "" && r.OperationID != "" && r.OperationID != request.ExpectedOperation {
		return ErrRecord
	}
	if request.NoNewNativeOperation && r.OperationID != "" {
		return ErrRecord
	}
	if r.ExitCode == 0 && (failure != "" || r.Pending) {
		return ErrRecord
	}
	return nil
}

func ValidateSourceScope(profile, root, expected string, source Source) error {
	for _, path := range []string{profile, root, source.Executable} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || !servicedef.ValidText(path) {
			return servicedef.ErrConfiguration
		}
	}
	if expected == "" || !utf8.ValidString(expected) || strings.IndexByte(expected, 0) >= 0 || source.Root != root || source.Context != expected {
		return servicedef.ErrConfiguration
	}
	return nil
}

// ValidateSourceConflict validates transported optional diagnostic data
// and its public failure association. Old replies without a detail stay valid.
func ValidateSourceConflict(detail *sourceconflict.SourceConflictDetail, failure, nextAction string, exitCode int) error {
	if detail == nil {
		return nil
	}
	if failure != "gateway_source_conflict" || nextAction != "inspect_same_profile" || exitCode != 1 || !detail.ValidPair() {
		return ErrRecord
	}
	return nil
}
