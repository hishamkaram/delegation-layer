package doctor_test

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	doctorreport "github.com/hishamkaram/delegation-layer/internal/app/doctor"
	"github.com/hishamkaram/delegation-layer/internal/tui/system"
	"github.com/hishamkaram/delegation-layer/internal/tui/system/internal/actionfixture"
)

func TestDoctorIncludesSchedulerAdvisoriesWithoutChangingExitPolicy(t *testing.T) {
	probe := &actionfixture.Backend{DoctorReport: doctorreport.Report{Scheduler: doctorreport.Scheduler{Issues: []doctorreport.Issue{{Area: "scheduler", Code: "migration_required", NextStep: "run scheduler migrate"}}}}}
	section := system.NewSection(probe, app.Arguments{}, t.TempDir())
	action := actionfixture.Find(t, section.Actions, "doctor")
	feedback := action.Run(t.Context(), app.Arguments{})
	if feedback.Err != nil || !strings.Contains(feedback.Body, "migration_required") || !strings.Contains(feedback.Body, "run scheduler migrate") {
		t.Fatalf("scheduler advisory missing: %+v", feedback)
	}
}
