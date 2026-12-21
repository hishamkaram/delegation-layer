package recheck

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

const (
	RecheckSchemaVersion   = 1
	RecheckStatusRecovered = "recovered"
	RecheckStatusRejected  = "rejected"
)

var (
	ErrInvalidRecheck     = errors.New("invalid recheck report")
	ErrRecheckNotRejected = prooferr.NewVerdict("recheck requires a rejected terminal task")
	ErrRecheckConflict    = prooferr.NewVerdict("recheck assessment conflict")
)

// RecheckReport is the durable derived assessment. It never replaces or
// mutates the source task's outcome, seal, raw manifest, payload, identity, or
// session records. Result is present only for a recovered answer.
type RecheckReport struct {
	SchemaVersion        int                                 `json:"schema_version"`
	AssessmentID         string                              `json:"assessment_id"`
	SourceOutcomeSHA256  string                              `json:"source_outcome_sha256"`
	SourceSealSHA256     string                              `json:"source_seal_sha256"`
	SourcePredicate      predicateref.PredicateRef           `json:"source_predicate"`
	SourceEvidenceSHA256 string                              `json:"source_evidence_sha256"`
	TargetPredicate      predicateref.PredicateRef           `json:"target_predicate"`
	Status               string                              `json:"status"`
	Diagnostics          []outputdiagnostic.OutputDiagnostic `json:"diagnostics,omitempty"`
	Result               *taskpayload.PayloadDescriptor      `json:"result,omitempty"`
}

// RecheckIdentity is the exact immutable input to assessment ID derivation.
type RecheckIdentity struct {
	SourceOutcomeSHA256 string                    `json:"source_outcome_sha256"`
	SourceSealSHA256    string                    `json:"source_seal_sha256"`
	TargetPredicate     predicateref.PredicateRef `json:"target_predicate"`
}

func RecheckAssessmentID(sourceOutcomeSHA256, sourceSealSHA256 string, target predicateref.PredicateRef) (string, error) {
	identity := RecheckIdentity{SourceOutcomeSHA256: sourceOutcomeSHA256, SourceSealSHA256: sourceSealSHA256, TargetPredicate: target}
	if err := validateRecheckIdentity(identity); err != nil {
		return "", err
	}
	data, err := controlrecord.MarshalCanonical(identity)
	if err != nil {
		return "", err
	}
	return taskdigest.ComputeSHA256(data), nil
}

func ValidateRecheckReport(report *RecheckReport) error {
	if report == nil {
		return ErrInvalidRecheck
	}
	if report.SchemaVersion != RecheckSchemaVersion {
		return fmt.Errorf("%w: schema version %d", taskfault.ErrUnsupportedSchema, report.SchemaVersion)
	}
	if err := taskdigest.ValidateSHA256(report.SourceOutcomeSHA256); err != nil {
		return fmt.Errorf("%w: source outcome digest: %w", ErrInvalidRecheck, err)
	}
	if err := taskdigest.ValidateSHA256(report.SourceSealSHA256); err != nil {
		return fmt.Errorf("%w: source seal digest: %w", ErrInvalidRecheck, err)
	}
	if err := predicateref.ValidatePredicateRef(report.SourcePredicate); err != nil {
		return fmt.Errorf("%w: source predicate: %w", ErrInvalidRecheck, err)
	}
	if err := taskdigest.ValidateSHA256(report.SourceEvidenceSHA256); err != nil {
		return fmt.Errorf("%w: source evidence digest: %w", ErrInvalidRecheck, err)
	}
	if err := predicateref.ValidatePredicateRef(report.TargetPredicate); err != nil {
		return fmt.Errorf("%w: target predicate: %w", ErrInvalidRecheck, err)
	}
	if report.SourcePredicate.Equal(report.TargetPredicate) {
		return fmt.Errorf("%w: target equals source predicate", ErrInvalidRecheck)
	}
	if report.Status != RecheckStatusRecovered && report.Status != RecheckStatusRejected {
		return fmt.Errorf("%w: invalid status %q", ErrInvalidRecheck, report.Status)
	}
	if err := outputdiagnostic.ValidateOutputDiagnostics(report.Diagnostics); err != nil {
		return fmt.Errorf("%w: diagnostics: %w", ErrInvalidRecheck, err)
	}
	identityID, err := RecheckAssessmentID(report.SourceOutcomeSHA256, report.SourceSealSHA256, report.TargetPredicate)
	if err != nil {
		return err
	}
	if report.AssessmentID != identityID {
		return fmt.Errorf("%w: assessment ID mismatch", ErrInvalidRecheck)
	}
	return validateRecheckResult(report)
}

func validateRecheckResult(report *RecheckReport) error {
	if report.Status == RecheckStatusRecovered {
		if report.Result == nil || report.Result.Basename != "result.txt" {
			return fmt.Errorf("%w: recovered report requires result", ErrInvalidRecheck)
		}
		if err := taskpayload.ValidatePayloadDescriptor(*report.Result); err != nil {
			return fmt.Errorf("%w: result: %w", ErrInvalidRecheck, err)
		}
	} else if report.Result != nil {
		return fmt.Errorf("%w: rejected report cannot contain result", ErrInvalidRecheck)
	}
	return nil
}

func validateRecheckIdentity(identity RecheckIdentity) error {
	if err := taskdigest.ValidateSHA256(identity.SourceOutcomeSHA256); err != nil {
		return fmt.Errorf("invalid recheck identity source outcome: %w", err)
	}
	if err := taskdigest.ValidateSHA256(identity.SourceSealSHA256); err != nil {
		return fmt.Errorf("invalid recheck identity source seal: %w", err)
	}
	if err := predicateref.ValidatePredicateRef(identity.TargetPredicate); err != nil {
		return fmt.Errorf("invalid recheck identity target: %w", err)
	}
	return nil
}
