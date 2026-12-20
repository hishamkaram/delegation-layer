package taskdir

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskrecheck "github.com/hishamkaram/delegation-layer/internal/task/recheck"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/assessment"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/interpretationbinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/payloadfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recheckbinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stageoutcome"
)

type recheckSource struct {
	recheckbinding.Source
	recheckDir     string
	relativeReport string
	relativeAnswer string
}

// Recheck verifies the original terminal evidence, then performs one pure
// offline recovery assessment. It never touches submission, supervisor, or
// provider execution records.
func (td *TaskDir) Recheck(interpreter predicate.RecoveryInterpreter) (result *assessment.Result, resultErr error) {
	if interpreter == nil {
		return nil, predicate.ErrRecoveryUnsupported
	}
	var recheckErr error
	resultErr = td.withRecheckLock(func() error {
		result, recheckErr = td.recheckOwned(interpreter)
		return recheckErr
	})
	return result, resultErr
}

// RecheckAvailable reports whether this source has an eligible target that has
// not already produced a validated derived report. It performs no evaluation
// and is used only to decorate collect's actionable failure envelope.
func (td *TaskDir) RecheckAvailable(interpreter predicate.RecoveryInterpreter) (available bool, resultErr error) {
	return td.RecheckAvailableContext(context.Background(), interpreter)
}

func (td *TaskDir) RecheckAvailableContext(ctx context.Context, interpreter predicate.RecoveryInterpreter) (available bool, resultErr error) {
	if err := persisttime.Err(ctx); err != nil {
		return false, err
	}
	if interpreter == nil {
		return false, predicate.ErrRecoveryUnsupported
	}
	resultErr = td.withRecheckLockContext(ctx, func() error {
		source, err := td.loadRecheckSourceContext(ctx, interpreter, ObserveControlReads)
		if err != nil {
			return err
		}
		reportExists, err := td.store.entryExists(filepath.Join(source.recheckDir, assessment.ReportName))
		if task.RecordAbsent(err) {
			available = true
			return nil
		}
		if err != nil {
			return err
		}
		if !reportExists {
			available = true
			return nil
		}
		_, err = td.readCachedRecheckContext(ctx, source, ObserveControlReads)
		return err
	})
	return available, resultErr
}

func (td *TaskDir) withRecheckLock(fn func() error) (resultErr error) {
	return td.withRecheckLockContext(context.Background(), fn)
}

func (td *TaskDir) withRecheckLockContext(parent context.Context, fn func() error) (resultErr error) {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	if err := td.store.maintLock.LockSH(ctx); err != nil {
		return err
	}
	if err := td.runLock.LockEX(ctx); err != nil {
		return errors.Join(err, td.store.maintLock.Unlock())
	}
	defer func() { resultErr = errors.Join(resultErr, td.runLock.Unlock(), td.store.maintLock.Unlock()) }()
	return fn()
}

func (td *TaskDir) recheckOwned(interpreter predicate.RecoveryInterpreter) (*assessment.Result, error) {
	source, err := td.loadRecheckSource(interpreter)
	if err != nil {
		return nil, err
	}
	// A recheck publishes a new assessment of the rejected outcome and its
	// seal, so both are proven durable before it is derived or returned.
	if err = td.store.acknowledgeDirectory(td.Dir); err != nil {
		return nil, err
	}

	if exists, existsErr := td.store.entryExists(filepath.Join(source.recheckDir, assessment.ReportName)); existsErr == nil && exists {
		return td.readCachedRecheck(source)
	} else if existsErr != nil && !task.RecordAbsent(existsErr) {
		return nil, existsErr
	}

	if err = td.store.mkdir(source.recheckDir, td.store.faultInjector); err != nil {
		return nil, err
	}
	input, err := td.interpretationInput(source.Seal)
	if err != nil {
		return nil, err
	}
	evidence, err := td.openValidatedEvidence(source.Seal)
	if err != nil {
		return nil, err
	}
	stage, err := td.newPayloadStageAt(source.recheckDir, assessment.AnswerName)
	if err != nil {
		return nil, errors.Join(err, evidence.Close())
	}
	interpretation, recoverErr := interpreter.Recover(input, evidence, stage)
	stage.expire()
	validationErr := errors.Join(
		recoverErr,
		evidence.Close(),
		stage.writeFailure(),
		taskinterpretation.ValidateInterpretation(interpretation),
		interpretationbinding.Validate(input, interpretation),
	)
	if validationErr != nil {
		return nil, errors.Join(validationErr, stage.discard())
	}

	report := source.Report(interpretation.Diagnostics)
	if err = td.finishRecheckPayload(stage, source.recheckDir, interpretation.Verdict, &report); err != nil {
		return nil, err
	}
	if err = taskrecheck.ValidateRecheckReport(&report); err != nil {
		return nil, err
	}
	return td.commitRecheckReport(source, &report)
}

func (td *TaskDir) finishRecheckPayload(stage *payloadStage, directory, verdict string, report *taskrecheck.RecheckReport) error {
	var err error
	if verdict == task.VerdictCommitted {
		if stage.size <= 0 {
			return prooferr.Classify(task.ErrInvariantFault, stage.discard())
		}
		if err = stage.finish(); err != nil {
			return errors.Join(err, stage.discard())
		}
		descriptor := stage.descriptor()
		if err = taskpayload.ValidatePayloadDescriptor(descriptor); err != nil {
			return errors.Join(err, stage.discard())
		}
		cleanupErr, commitErr := td.commitPayloadStage(stage)
		if cleanupErr != nil || commitErr != nil {
			return errors.Join(cleanupErr, commitErr)
		}
		report.Status = taskrecheck.RecheckStatusRecovered
		report.Result = &descriptor
	} else {
		if err = stage.discard(); err != nil {
			return err
		}
		resultExists, existsErr := td.store.entryExists(filepath.Join(directory, assessment.AnswerName))
		if existsErr != nil && !task.RecordAbsent(existsErr) {
			return existsErr
		}
		if resultExists {
			return taskrecheck.ErrRecheckConflict
		}
		report.Status = taskrecheck.RecheckStatusRejected
	}
	return nil
}

func (td *TaskDir) loadRecheckSource(interpreter predicate.RecoveryInterpreter) (*recheckSource, error) {
	return td.loadRecheckSourceContext(context.Background(), interpreter, ProveControlReads)
}

func (td *TaskDir) loadRecheckSourceContext(ctx context.Context, interpreter predicate.RecoveryInterpreter, onRefusal ControlReading) (*recheckSource, error) {
	_, meta, specHash, metaHash, err := td.loadAndValidatePreparedSet()
	if err != nil {
		return nil, td.publicationRefusal(onRefusal, err)
	}
	seal, err := td.readSealForDecision(ctx, meta.Predicate, specHash, metaHash, onRefusal)
	if err != nil {
		return nil, err
	}
	// readWinner verifies the original payload and rehashes the full raw manifest,
	// including when an existing derived assessment is reused.
	outcome, err := td.readWinnerContext(ctx, meta, specHash, metaHash, onRefusal)
	if err != nil {
		return nil, err
	}
	if err = recheckbinding.ValidateOriginal(outcome, seal); err != nil {
		return nil, td.publicationRefusal(onRefusal, err)
	}
	sourceOutcomeSHA256, _, err := td.store.fileDigestContext(ctx, filepath.Join(td.Dir, "outcome.json"))
	if err != nil {
		return nil, err
	}
	sourceSealSHA256, _, err := td.store.fileDigestContext(ctx, filepath.Join(td.Dir, "provider.exit"))
	if err != nil {
		return nil, err
	}
	target, err := recheckbinding.Target(interpreter)
	if err != nil {
		return nil, err
	}
	// A valid target can still be ineligible for this specific published
	// source. Only that comparison depends on the records we read.
	if !recheckbinding.Supports(interpreter, outcome.Predicate, target) {
		if onRefusal == ObserveControlReads {
			return nil, predicate.ErrRecoveryUnsupported
		}
		return nil, td.ProvePreparedConflict(predicate.ErrRecoveryUnsupported)
	}
	assessmentID, err := taskrecheck.RecheckAssessmentID(sourceOutcomeSHA256, sourceSealSHA256, target)
	if err != nil {
		return nil, err
	}
	relativeDir, relativeReport, relativeAnswer := assessment.RelativePaths(assessmentID)
	return &recheckSource{
		Source: recheckbinding.Source{
			Outcome:             outcome,
			Seal:                seal,
			SourceOutcomeSHA256: sourceOutcomeSHA256,
			SourceSealSHA256:    sourceSealSHA256,
			Target:              target,
			AssessmentID:        assessmentID,
		},
		recheckDir:     filepath.Join(td.Dir, relativeDir),
		relativeReport: relativeReport,
		relativeAnswer: relativeAnswer,
	}, nil
}

// readCachedRecheck returns an existing report as the recheck's result, so
// it repeats the report's directory barrier: the publication that linked it
// can have failed afterwards. An availability offer reads the same report
// through readCachedRecheckContext and syncs nothing.
func (td *TaskDir) readCachedRecheck(source *recheckSource) (*assessment.Result, error) {
	result, err := td.readCachedRecheckContext(context.Background(), source, ProveControlReads)
	if err != nil {
		return nil, err
	}
	if err = td.acknowledgeRecord(source.relativeReport); err != nil {
		return nil, err
	}
	return result, nil
}

func (td *TaskDir) readCachedRecheckContext(ctx context.Context, source *recheckSource, onRefusal ControlReading) (*assessment.Result, error) {
	path := filepath.Join(source.recheckDir, assessment.ReportName)
	data, err := td.store.readBytesContext(ctx, path, controlrecord.MaxControlRecordSize)
	// A failed open reads no report. An oversized report and a refusal
	// based on the report or its result need proof in the report directory.
	if err != nil && !errors.Is(err, controlrecord.ErrControlRecordTooBig) {
		return nil, err
	}
	var result *assessment.Result
	if err == nil {
		result, err = td.validateCachedRecheckContext(ctx, source, data)
	}
	if err != nil && onRefusal != ObserveControlReads {
		err = td.store.visibleRecordRefusal(source.recheckDir, err)
	}
	return result, err
}

func (td *TaskDir) validateCachedRecheckContext(ctx context.Context, source *recheckSource, data []byte) (*assessment.Result, error) {
	report, err := source.DecodeCached(data)
	if err != nil {
		return nil, err
	}
	if err = td.validateRecheckPayloadContext(ctx, source.recheckDir, report); err != nil {
		return nil, err
	}
	return assessment.New(report, source.relativeReport, source.relativeAnswer), nil
}

func (td *TaskDir) validateRecheckPayloadContext(ctx context.Context, directory string, report *taskrecheck.RecheckReport) error {
	resultPath := filepath.Join(directory, assessment.AnswerName)
	resultExists, err := td.store.entryExists(resultPath)
	if err != nil && !task.RecordAbsent(err) {
		return err
	}
	if report.Result != nil {
		if !resultExists {
			return task.ErrEvidenceFault
		}
		digest, size, digestErr := td.store.fileDigestContext(ctx, resultPath)
		if digestErr != nil {
			return payloadfault.Dependency(digestErr)
		}
		if digest != report.Result.SHA256 || size != report.Result.Length {
			return task.ErrEvidenceFault
		}
	} else if resultExists {
		return task.ErrEvidenceFault
	}
	return nil
}

func (td *TaskDir) commitRecheckReport(source *recheckSource, report *taskrecheck.RecheckReport) (*assessment.Result, error) {
	data, err := controlrecord.MarshalCanonical(report)
	if err != nil {
		return nil, err
	}
	committed, cleanupErr, commitErr := td.store.stageAndCommit(source.recheckDir, assessment.ReportName, data, td.store.faultInjector)
	if stageoutcome.Winner(commitErr, cleanupErr) && !committed {
		cached, readErr := td.readCachedRecheck(source)
		if readErr != nil {
			return cached, errors.Join(cleanupErr, readErr)
		}
		winnerData, marshalErr := controlrecord.MarshalCanonical(cached.Report)
		if marshalErr != nil {
			return cached, errors.Join(cleanupErr, marshalErr)
		}
		if !bytes.Equal(data, winnerData) {
			return cached, prooferr.Classify(taskrecheck.ErrRecheckConflict, cleanupErr)
		}
		return cached, cleanupErr
	}
	if commitErr != nil || cleanupErr != nil {
		return nil, errors.Join(cleanupErr, commitErr)
	}
	if !committed {
		return nil, prooferr.ErrUncertainDurability
	}
	return assessment.New(report, source.relativeReport, source.relativeAnswer), nil
}
