package profilefixture

import (
	"github.com/hishamkaram/delegation-layer/internal/execution"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/launchfiles"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func Request() taskspec.TaskRecord {
	return taskspec.TaskRecord{
		Provider:        "alpha:print",
		Mode:            "read-only",
		CanonicalCwd:    "/workspace",
		RequestedConfig: taskrequest.TaskConfig{Permission: "read-only", Budget: "1s"},
		BudgetNanos:     1_000_000_000,
	}
}

func ArtifactPlan(request taskspec.TaskRecord) execution.Plan {
	ref := predicateref.PredicateRef{Adapter: request.Provider, Mode: request.Mode, Version: "1", SHA256: taskdigest.ComputeSHA256([]byte(request.Provider + "/" + request.Mode))}
	return execution.Plan{
		Executable:           "/bin/provider",
		Arguments:            []string{"--settings", "", "--extra", "", "--output", "", "-"},
		Directory:            request.CanonicalCwd,
		Predicate:            ref,
		InputFiles:           []launchfiles.InputFile{{Name: "settings.json", ArgumentIndex: 1, Content: `{"mode":"read-only"}`}},
		OutputArtifacts:      []launchfiles.OutputArtifact{{Name: "answer.txt", ArgumentIndex: 5}},
		OutputWriterContract: launchfiles.OutputWriterProcessExitEOF,
	}
}
