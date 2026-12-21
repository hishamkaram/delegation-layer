package timeoutproof

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	stopfacts "github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Seed(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	_, meta, err := td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	submission, err := td.PrepareSubmission(meta.SupervisorConfig)
	if err != nil {
		t.Fatal(err)
	}
	if err = submission.Release(); err != nil {
		t.Fatal(err)
	}
	submit, err := td.ReadSubmission()
	if err != nil {
		t.Fatal(err)
	}
	ref := submit.Supervisor
	if err = td.RecordSupervisorReceipt(supervisorreceipt.SupervisorReceipt{
		SchemaVersion:        task.SchemaVersion,
		RootID:               submit.RootID,
		TaskID:               submit.TaskID,
		SpecSHA256:           submit.SpecSHA256,
		MetaSHA256:           submit.MetaSHA256,
		NumericTaskID:        7,
		Label:                submit.Label,
		ConfigPath:           ref.ConfigPath,
		ConfigDigest:         ref.ConfigDigest,
		Endpoint:             ref.Endpoint,
		ObservedVersion:      ref.ObservedVersion,
		ClientExecutable:     ref.ClientExecutable,
		ClientSHA256:         ref.ClientSHA256,
		ResolvedConfigSHA256: ref.ResolvedConfigSHA256,
	}); err != nil {
		t.Fatal(err)
	}
	stopID := "budget"
	stop, err := td.PrepareStop(stopID, "budget", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err = stop.Release(); err != nil {
		t.Fatal(err)
	}
	if err = td.RecordStopReplyContext(t.Context(), stopID, stopfacts.StopReplyFacts{NumericTaskID: 7, Action: "kill", Acknowledged: true, Message: "accepted"}); err != nil {
		t.Fatal(err)
	}
	if err = td.RecordStopObservationContext(t.Context(), stopID, stopfacts.StopObservationFacts{NumericTaskID: 7, State: "ended", Terminated: true}); err != nil {
		t.Fatal(err)
	}
}
