package recheckbinding

import (
	"bytes"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskrecheck "github.com/hishamkaram/delegation-layer/internal/task/recheck"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
)

type Source struct {
	Outcome             *taskoutcome.OutcomeRecord
	Seal                *exitrecord.ProviderExitRecord
	SourceOutcomeSHA256 string
	SourceSealSHA256    string
	Target              predicateref.PredicateRef
	AssessmentID        string
}

func ValidateOriginal(outcome *taskoutcome.OutcomeRecord, seal *exitrecord.ProviderExitRecord) error {
	if outcome.Verdict != task.VerdictRejected {
		return taskrecheck.ErrRecheckNotRejected
	}
	if !outcome.Predicate.Equal(seal.Predicate) || outcome.EvidenceSHA256 != seal.ManifestSHA256 {
		return task.ErrEvidenceFault
	}

	return nil
}

func Target(interpreter predicate.RecoveryInterpreter) (predicateref.PredicateRef, error) {
	target := interpreter.Target()
	if err := predicateref.ValidatePredicateRef(target); err != nil {
		return predicateref.PredicateRef{}, fmt.Errorf("invalid recovery target: %w", err)
	}
	if !target.Equal(interpreter.Reference()) {
		return predicateref.PredicateRef{}, predicate.ErrRecoveryUnsupported
	}
	return target, nil
}

func Supports(interpreter predicate.RecoveryInterpreter, original, target predicateref.PredicateRef) bool {
	return !original.Equal(target) && interpreter.CanRecover(original)
}

func (source Source) Report(diagnostics []outputdiagnostic.OutputDiagnostic) taskrecheck.RecheckReport {
	return taskrecheck.RecheckReport{
		SchemaVersion:        taskrecheck.RecheckSchemaVersion,
		AssessmentID:         source.AssessmentID,
		SourceOutcomeSHA256:  source.SourceOutcomeSHA256,
		SourceSealSHA256:     source.SourceSealSHA256,
		SourcePredicate:      source.Outcome.Predicate,
		SourceEvidenceSHA256: source.Outcome.EvidenceSHA256,
		TargetPredicate:      source.Target,
		Diagnostics:          outputdiagnostic.CloneOutputDiagnostics(diagnostics),
	}
}

func (source Source) DecodeCached(data []byte) (*taskrecheck.RecheckReport, error) {
	var report taskrecheck.RecheckReport
	if err := controlrecord.DecodeStrict(data, &report); err != nil {
		return nil, recordfault.Content(prooferr.Classify(task.ErrEvidenceFault, err))
	}
	canonical, err := controlrecord.MarshalCanonical(&report)
	if err != nil {
		return nil, recordfault.Content(err)
	}
	if !bytes.Equal(data, canonical) {
		return nil, task.ErrEvidenceFault
	}
	if err = taskrecheck.ValidateRecheckReport(&report); err != nil {
		return nil, recordfault.Content(err)
	}
	if report.AssessmentID != source.AssessmentID || report.SourceOutcomeSHA256 != source.SourceOutcomeSHA256 || report.SourceSealSHA256 != source.SourceSealSHA256 || !report.SourcePredicate.Equal(source.Outcome.Predicate) || !report.SourcePredicate.Equal(source.Seal.Predicate) || report.SourceEvidenceSHA256 != source.Outcome.EvidenceSHA256 || !report.TargetPredicate.Equal(source.Target) {
		return nil, taskrecheck.ErrRecheckConflict
	}
	return &report, nil
}
