package response_test

import (
	"errors"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/targetabsence"
)

// A caller follows the fact's next action. Advice to correct a value must be the
// whole story; the name of a damaged record stays true beside another fault.
func TestAdviceToCorrectAValueIsGivenOnlyForTheWholeError(t *testing.T) {
	class, closeFault := errors.New("class"), errors.New("close failed")
	missing := targetabsence.MissingTask("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", errors.New("absent"))
	damaged := &controlfact.ControlFactError{ResourceKind: "task", ReasonCode: "evidence_unreadable", NextAction: "inspect_evidence", Cause: errors.New("damaged")}
	for name, tc := range map[string]struct {
		err    error
		reason string
	}{
		"missing":                         {missing, targetabsence.TaskNotFound},
		"missing, classified":             {prooferr.Classify(class, missing), targetabsence.TaskNotFound},
		"missing and a failed close":      {errors.Join(missing, closeFault), ""},
		"missing and close, classified":   {prooferr.Classify(class, missing, closeFault), ""},
		"damaged record":                  {damaged, "evidence_unreadable"},
		"damaged record and failed close": {errors.Join(damaged, closeFault), "evidence_unreadable"},
	} {
		// An earlier answer of the same command must not outlive a later fault.
		response, reason := controlresponse.New("status"), ""
		response.SetError(missing)
		response.SetError(tc.err)
		if response.ControlFact != nil {
			reason = response.ControlFact.ReasonCode
		}
		if reason != tc.reason || (controlresponse.FactOf(tc.err) != nil) != (tc.reason != "") {
			t.Errorf("%s: %+v, want reason %q", name, response.ControlFact, tc.reason)
		}
	}
}
