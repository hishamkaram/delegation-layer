package guifailure_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	gatewayfailure "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/failure"
	gatewayoutput "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/output"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	guiresume "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/resume"
	guitarget "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/target"
)

func TestGUIUpgradeTargetAndUnsupportedProjectionRequiresPureConsistentGraphs(t *testing.T) {
	unavailable := guitarget.NewTargetError(guitarget.TargetUnavailable, os.ErrNotExist)
	changed := guitarget.NewTargetError(guitarget.TargetChanged, nil)
	unsupported := guiresume.NewGUIUpgradeResumeRefusal(guiresume.GUIUpgradeResumeUnsupported)
	for _, test := range []struct {
		name    string
		err     error
		failure string
	}{
		{"unavailable", unavailable, "gateway_upgrade_target_unavailable"},
		{"changed", changed, "gateway_upgrade_target_changed"},
		{"unsupported", unsupported, "gateway_upgrade_resume_unsupported"},
		{"same target join", errors.Join(unavailable, unavailable), "gateway_upgrade_target_unavailable"},
		{"same unsupported join", errors.Join(unsupported, unsupported), "gateway_upgrade_resume_unsupported"},
		{"different target join", errors.Join(unavailable, changed), "gateway_upgrade_record_invalid"},
		{"record fault", errors.Join(unavailable, guiupgrade.ErrRecord), "gateway_upgrade_record_invalid"},
		{"bare missing fault", errors.Join(unavailable, os.ErrNotExist), "gateway_upgrade_record_invalid"},
		{"I/O fault", errors.Join(unavailable, errors.New("/private/canary I/O fault")), "gateway_upgrade_record_invalid"},
		{"context fault", errors.Join(unavailable, context.Canceled), "gateway_upgrade_record_invalid"},
		{"unsupported context fault", errors.Join(unsupported, context.Canceled), ""},
		{"unsupported record fault", errors.Join(unsupported, guiupgrade.ErrRecord), "gateway_upgrade_record_invalid"},
	} {
		t.Run(test.name, func(t *testing.T) {
			failure, next, code := gatewayfailure.Project(test.err)
			if test.failure != "" && (failure != test.failure || next == "" || code != 1) {
				t.Fatalf("wrong graph projection: %s %s exit=%d", failure, next, code)
			}
			if test.failure == "" && failure == "gateway_upgrade_resume_unsupported" {
				t.Fatal("mixed fault hidden by unsupported refusal")
			}
			var output, diagnostic bytes.Buffer
			gatewayoutput.Present(gatewayreply.Response{Action: "upgrade"}, test.err, false, &output, &diagnostic)
			if strings.Contains(diagnostic.String(), "/private/canary") {
				t.Fatal("underlying target cause echoed")
			}
		})
	}
}
