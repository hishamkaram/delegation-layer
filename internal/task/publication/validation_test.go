package publication

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/internal/sealfixture"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func TestTerminalOutcomeSelfContainedValidation(t *testing.T) {
	seal := sealfixture.New(t, []byte("ok"))
	valid := taskoutcome.OutcomeRecord{SchemaVersion: task.SchemaVersion, RootID: seal.RootID, TaskID: seal.TaskID, SpecSHA256: seal.SpecSHA256, MetaSHA256: seal.MetaSHA256, EvidenceSHA256: seal.ManifestSHA256, Predicate: seal.Predicate, Verdict: task.VerdictCommitted, Payload: taskpayload.PayloadDescriptor{Basename: "result.txt", Length: 2, SHA256: taskdigest.ComputeSHA256([]byte("ok"))}}
	for _, verdict := range []string{task.VerdictCommitted, task.VerdictRejected} {
		t.Run(verdict, func(t *testing.T) {
			r := valid
			r.Verdict = verdict
			if verdict == task.VerdictRejected {
				r.Payload.Basename = "publish.reject"
			}
			pub, err := ReducePublication(&r, true, r.Payload.Length, r.Payload.SHA256, nil)
			if err != nil || pub.String() != verdict {
				t.Fatalf("valid terminal without seal: %s %v", pub, err)
			}
			missingPredicate := r
			missingPredicate.Predicate = predicateref.PredicateRef{}
			if pub, err := ReducePublication(&missingPredicate, true, 2, r.Payload.SHA256, nil); err == nil || pub != task.PublicationUnknown {
				t.Fatal("missing predicate terminal")
			}
			r.Payload.Length = 0
			r.Payload.SHA256 = taskdigest.ComputeSHA256(nil)
			if pub, err := ReducePublication(&r, true, 0, r.Payload.SHA256, nil); err == nil || pub != task.PublicationUnknown {
				t.Fatal("empty payload terminal")
			}
		})
	}
}
