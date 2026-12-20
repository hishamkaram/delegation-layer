package collectionview_test

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/collectionview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	taskcollectwinner "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collectwinner"
)

func TestCollectionInspectionWinnerUsesVerdictAfterPendingRace(t *testing.T) {
	cases := []struct {
		name        string
		verdict     string
		publication task.Publication
		code        int
	}{
		{name: "committed", verdict: task.VerdictCommitted, publication: task.PublicationCommitted, code: 0},
		{name: "rejected", verdict: task.VerdictRejected, publication: task.PublicationRejected, code: 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			response := controlresponse.New("collect")
			outcome := &taskoutcome.OutcomeRecord{Verdict: tc.verdict, Payload: taskpayload.PayloadDescriptor{Basename: "result.txt"}}
			inspection := &taskfacts.TaskInspection{Publication: tc.publication, Outcome: outcome}
			winner, collectErr, handled := taskcollectwinner.CollectionInspectionOutcome(inspection, errors.Join(task.ErrNoSeal, task.ErrLockBusy), nil, nil)
			if !handled || winner == nil {
				t.Fatalf("pending race lost terminal inspection: handled=%t winner=%+v err=%v", handled, winner, collectErr)
			}
			result := commandcapture.Of(collectionview.Result(response, winner, collectErr))
			if !handled || result.Code != tc.code || result.Err != nil || result.Response.Outcome != outcome {
				t.Fatalf("pending race lost terminal verdict: handled=%t result=%+v", handled, result)
			}
		})
	}
	infra := errors.New("inspection storage failed")
	response := controlresponse.New("collect")
	outcome := &taskoutcome.OutcomeRecord{Verdict: task.VerdictRejected, Payload: taskpayload.PayloadDescriptor{Basename: "publish.reject"}}
	inspection := &taskfacts.TaskInspection{Publication: task.PublicationRejected, Outcome: outcome}
	winner, collectErr, handled := taskcollectwinner.CollectionInspectionOutcome(inspection, errors.Join(task.ErrNoSeal, infra), nil, nil)
	if !handled || winner == nil {
		t.Fatalf("infrastructure fault lost terminal inspection: handled=%t winner=%+v err=%v", handled, winner, collectErr)
	}
	result := commandcapture.Of(collectionview.Result(response, winner, collectErr))
	if !handled || result.Code != 1 || !errors.Is(result.Err, infra) || result.Response.Outcome != outcome {
		t.Fatalf("joined infrastructure fault was downgraded: handled=%t result=%+v", handled, result)
	}
}
