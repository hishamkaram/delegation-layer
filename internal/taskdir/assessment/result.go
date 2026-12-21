package assessment

import (
	"path/filepath"

	taskrecheck "github.com/hishamkaram/delegation-layer/internal/task/recheck"
)

const (
	ReportName = "report.json"
	AnswerName = "result.txt"
)

// Result describes a durable derived assessment. Paths are relative to
// the task directory so public callers never need to reconstruct state-root
// internals or receive provider output in a control response.
type Result struct {
	AssessmentID string
	Report       *taskrecheck.RecheckReport
	ReportPath   string
	AnswerPath   string
}

// RelativePaths names the evidence directory and both possible artifacts.
func RelativePaths(assessmentID string) (directory, report, answer string) {
	directory = filepath.Join("rechecks", assessmentID)
	return directory, filepath.Join(directory, ReportName), filepath.Join(directory, AnswerName)
}

func New(report *taskrecheck.RecheckReport, reportPath, answerPath string) *Result {
	result := &Result{AssessmentID: report.AssessmentID, Report: report, ReportPath: reportPath}
	if report.Result != nil {
		result.AnswerPath = answerPath
	}
	return result
}
