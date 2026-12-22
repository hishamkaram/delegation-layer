package responsehuman_test

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/responsehuman"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorguidance"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
)

func TestSupervisorExplainsWhyReplayIsUnsafe(t *testing.T) {
	r := supervisorview.New("ensure-owner")
	c := r.SupervisorControl
	c.ClientFailures = []supervisorfailure.ClientFailure{{Phase: "mutation", Step: "reply_read", Cause: "transport", OutcomeUnknown: true}, {Phase: "mutation", Step: "cleanup", Cause: "other"}}
	c.Guidance = supervisorguidance.Explain(*c)
	var out strings.Builder
	if err := responsehuman.Write(&out, r); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"reply_read", "transport", "cleanup", "outcome_unknown=true", "Do not repeat", "stop_and_report"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("lost %s: %s", want, out.String())
		}
	}
	c.ClientFailures = nil
	c.ReasonCode = "owner_upgrade_unsupported"
	if guidance := supervisorguidance.Explain(*c); !strings.Contains(guidance, "does not support") {
		t.Errorf("unexplained owner refusal: %s", guidance)
	}
}
