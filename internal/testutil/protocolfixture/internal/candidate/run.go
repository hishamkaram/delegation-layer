package candidate

import (
	"flag"
	"fmt"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	injection "github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/checkpoint"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/cleanup"
	collection "github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/collection"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/controlfile"
)

// candidate deliberately competes with the pure predicate in tests. The normal
// collect command has no caller-controlled answer or verdict.
func Run(args []string, cleanupResult *cleanup.Result) int {
	fs := flag.NewFlagSet("candidate", flag.ContinueOnError)
	root := fs.String("root", "", "store root")
	id := fs.String("task-id", "", "task ID")
	basename := fs.String("file", "result.txt", "candidate payload basename")
	content := fs.String("content", "candidate content", "candidate payload")
	verdict := fs.String("verdict", task.VerdictCommitted, "candidate verdict")
	recordFile := fs.String("candidate-record", "", "bounded explicit candidate outcome fixture")
	checkpoints := injection.Register(fs)
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *root == "" || *id == "" {
		return 2
	}
	s, err := taskdir.OpenStore(*root)
	if err != nil {
		return collection.Error(err)
	}
	defer cleanupResult.CloseStore(s)
	s.SetFaultInjector(checkpoints)
	td, err := s.OpenTask(*id)
	if err != nil {
		return collection.Error(err)
	}
	defer cleanupResult.CloseTask(td)
	if *recordFile != "" {
		data, readErr := controlfile.Read(*recordFile)
		if readErr != nil {
			fmt.Fprintln(os.Stderr, readErr)
			return 1
		}
		var candidate taskoutcome.OutcomeRecord
		if readErr = controlrecord.DecodeStrict(data, &candidate); readErr != nil {
			fmt.Fprintln(os.Stderr, readErr)
			return 1
		}
		outcome, cleanupErr, pubErr := td.PublishRecordCandidateForTest(&candidate, []byte(*content))
		return collection.Result(td, outcome, cleanupErr, pubErr, false)
	}
	outcome, cleanupErr, pubErr := td.PublishCandidateForTest(*verdict, *basename, []byte(*content), predicateref.FixturePredicateRef())
	return collection.Result(td, outcome, cleanupErr, pubErr, false)
}
