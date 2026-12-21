package recheckcommand

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/taskview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/recheckrun"

	"github.com/hishamkaram/delegation-layer/internal/app/tasktarget"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskrecheck "github.com/hishamkaram/delegation-layer/internal/task/recheck"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	taskassessment "github.com/hishamkaram/delegation-layer/internal/taskdir/assessment"
)

func Run(response controlresponse.Envelope, store *taskdir.Store, td *taskdir.TaskDir, registry predicate.Registry) (controlresponse.Envelope, int, error) {
	result, err := recheckrun.Recheck(td, registry)
	taskview.FillInspection(&response, result.Inspection)
	if classified, changed := tasktarget.Failure(context.Background(), store, td.TaskID, err); changed {
		// A task retired after it was opened is the public task_pruned fact.
		return commandfailure.Result(response, classified, 1)
	}
	if err != nil {
		return commandfailure.Result(response, err, recheckFailureCode(result.Stage, err))
	}
	assessment := result.Assessment
	response.Recheck = recheckResponse(assessment, td.Dir)
	response.Error = ""
	response.Failure = nil
	response.Diagnostics = nil
	taskview.ApplyDiagnostics(&response, assessment.Report.Diagnostics)
	if assessment.Report.Status == taskrecheck.RecheckStatusRecovered {
		return response, 0, nil
	}
	return response, 4, nil
}

func recheckFailureCode(stage recheckrun.RecheckStage, err error) int {
	switch stage {
	case recheckrun.RecheckEligibility, recheckrun.RecheckInterpreter:
		return 2
	case recheckrun.RecheckAssessment:
		if prooferr.DecisionIs(err, predicate.ErrRecoveryUnsupported) || prooferr.DecisionIs(err, predicate.ErrRecoveryAmbiguous) || prooferr.DecisionIs(err, taskrecheck.ErrRecheckNotRejected) || prooferr.DecisionIs(err, taskfault.ErrUnsupportedSchema) {
			return 2
		}
	case recheckrun.RecheckInspection:
		if errors.Is(err, taskfault.ErrUnsupportedSchema) {
			return 2
		}
	}
	return 1
}

func recheckResponse(result *taskassessment.Result, taskPath string) *controlresponse.Recheck {
	if result == nil || result.Report == nil {
		return nil
	}
	report := result.Report
	response := &controlresponse.Recheck{
		Status:               report.Status,
		AssessmentID:         report.AssessmentID,
		SourceOutcomeSHA256:  report.SourceOutcomeSHA256,
		SourceSealSHA256:     report.SourceSealSHA256,
		SourceEvidenceSHA256: report.SourceEvidenceSHA256,
		SourcePredicate:      report.SourcePredicate,
		Target:               report.TargetPredicate,
		ReportPath:           filepath.Join(taskPath, result.ReportPath),
		Diagnostics:          outputdiagnostic.CloneOutputDiagnostics(report.Diagnostics),
	}
	if report.Result != nil {
		answer := *report.Result
		response.Answer = &answer
		response.AnswerPath = filepath.Join(taskPath, result.AnswerPath)
	}
	return response
}
