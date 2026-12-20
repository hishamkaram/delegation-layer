package guifailure_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	gatewayfailure "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/failure"
	gatewayoutput "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/output"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	guiresume "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/resume"
)

func TestRetainedCurrentRefusalCodesUseOnlyPureConsistentGraphs(t *testing.T) {
	absent := guiresume.NewGUIUpgradeResumeRefusal(guiresume.GUIUpgradeResumeAbsent)
	incomplete := guiresume.NewGUIUpgradeResumeRefusal(guiresume.GUIUpgradeResumeIncomplete)
	for _, test := range []struct {
		name    string
		err     error
		failure string
	}{
		{"absent", absent, "gateway_upgrade_resume_absent"},
		{"incomplete", incomplete, "gateway_upgrade_resume_incomplete"},
		{"not eligible", guiresume.NewGUIUpgradeResumeRefusal(guiresume.GUIUpgradeResumeNotEligible), "gateway_upgrade_resume_not_eligible"},
		{"same join", errors.Join(absent, absent), "gateway_upgrade_resume_absent"},
		{"different join", errors.Join(absent, incomplete), ""},
		{"record fault", errors.Join(absent, guiupgrade.ErrRecord), "gateway_upgrade_record_invalid"},
		{"context fault", errors.Join(absent, context.Canceled), ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			failure, next, code := gatewayfailure.Project(test.err)
			if test.failure != "" && (failure != test.failure || code != 1) {
				t.Fatalf("wrong refusal/fault mapping: %s %d", failure, code)
			}
			if test.failure == "" && strings.HasPrefix(failure, "gateway_upgrade_resume_") {
				t.Fatal("mixed fault hidden by refusal")
			}
			if strings.HasPrefix(failure, "gateway_upgrade_resume_") && next != "inspect_same_profile" {
				t.Fatal("refusal gained retry authority")
			}
			var output, diagnostic bytes.Buffer
			gatewayoutput.Present(gatewayreply.Response{Action: "upgrade"}, test.err, false, &output, &diagnostic)
			if test.name == "absent" && !strings.Contains(diagnostic.String(), "no retained GUI upgrade is available") {
				t.Fatal("human refusal summary missing")
			}
		})
	}
}
