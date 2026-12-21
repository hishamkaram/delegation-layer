package collection

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	injection "github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/checkpoint"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/cleanup"
	fixtureoutput "github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/output"
)

func Error(err error) int {
	fmt.Fprintf(os.Stderr, "collection: %v\n", err)
	// A failed proof decides no other class, so it is checked first.
	switch {
	case errors.Is(err, prooferr.ErrUncertainDurability):
		return 13
	case prooferr.DecisionIs(err, task.ErrOutcomeConflict):
		return 4
	case prooferr.DecisionIs(err, task.ErrInvariantFault):
		return 5
	case prooferr.DecisionIs(err, task.ErrNoSeal):
		return 14
	case prooferr.DecisionIs(err, task.ErrEvidenceFault), errors.Is(err, task.ErrIncompatiblePredicate):
		return 15
	case errors.Is(err, task.ErrLockBusy):
		return 16
	default:
		return 1
	}
}

func writeOutcomePayload(td *taskdir.TaskDir, outcome *taskoutcome.OutcomeRecord) int {
	payload, err := td.OpenPayload(outcome)
	if err != nil {
		return Error(err)
	}
	_, copyErr := io.Copy(os.Stdout, payload)
	if err = errors.Join(copyErr, payload.Close()); err != nil {
		return Error(err)
	}
	return 0
}

func writeOutcomeControl(outcome *taskoutcome.OutcomeRecord, cleanupErr, pubErr error) int {
	status := "published"
	if pubErr != nil {
		status = "conflict"
	}
	result := map[string]any{"status": status, "task_id": outcome.TaskID, "verdict": outcome.Verdict, "payload_digest": outcome.Payload.SHA256, "outcome": outcome}
	if pubErr != nil {
		result["error"] = pubErr.Error()
	}
	if cleanupErr != nil {
		result["cleanup_error"] = cleanupErr.Error()
	}
	return fixtureoutput.JSON(result)
}

func Result(td *taskdir.TaskDir, outcome *taskoutcome.OutcomeRecord, cleanupErr, pubErr error, rawOutput bool) int {
	// An outcome returned beside a failed proof is not established, so it is
	// never projected.
	if outcome != nil && !errors.Is(pubErr, prooferr.ErrUncertainDurability) {
		var code int
		if rawOutput {
			code = writeOutcomePayload(td, outcome)
		} else {
			code = writeOutcomeControl(outcome, cleanupErr, pubErr)
		}
		if code != 0 {
			return code
		}
	}
	if pubErr != nil {
		return Error(pubErr)
	}
	if cleanupErr != nil {
		return Error(cleanupErr)
	}
	if outcome == nil {
		return Error(errors.New("collection returned no outcome"))
	}
	return 0
}

func Run(args []string, cleanupResult *cleanup.Result) int {
	fs := flag.NewFlagSet("collect", flag.ContinueOnError)
	root := fs.String("root", "", "store root")
	id := fs.String("task-id", "", "task ID")
	wrong := fs.Bool("wrong-predicate", false, "request an unavailable predicate version")
	raw := fs.Bool("raw-output", false, "stream exact terminal payload instead of control JSON")
	checkpoints := injection.Register(fs)
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *root == "" || *id == "" {
		return 2
	}
	s, err := taskdir.OpenStore(*root)
	if err != nil {
		return Error(err)
	}
	defer cleanupResult.CloseStore(s)
	s.SetFaultInjector(checkpoints)
	td, err := s.OpenTask(*id)
	if err != nil {
		return Error(err)
	}
	defer cleanupResult.CloseTask(td)
	predicate := predicateref.FixturePredicateRef()
	if *wrong {
		predicate.Version = "unavailable"
	}
	outcome, cleanupErr, pubErr := td.Collect(predicate)
	return Result(td, outcome, cleanupErr, pubErr, *raw)
}
