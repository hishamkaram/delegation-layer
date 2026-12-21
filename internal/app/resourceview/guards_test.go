package resourceview

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	resourcemonitor "github.com/hishamkaram/delegation-layer/internal/resourceadmission/monitor"
)

func TestResourceGuardDisabledEvidenceIsExplicitAndDerived(t *testing.T) {
	policy := resourceadmission.GuardPolicy{DisableCPU: true, DisableMemory: true}
	assessment, err := resourcemonitor.NewChecker(policy).Check(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	response := Project(&assessment, nil)
	if response.Status != Clear || !reflect.DeepEqual(response.DisabledGuards, []string{"cpu", "memory"}) || len(response.Warnings) != 0 {
		t.Fatalf("projection=%+v", response)
	}
}

func TestResourceGuardEvidenceKeepsDefaultWireAndHumanOptOut(t *testing.T) {
	assessment := resourceadmission.NewAssessment(time.Now(), resourceadmission.Scope{}, resourceadmission.Findings{})
	encoded, err := json.Marshal(Project(&assessment, nil))
	if err != nil || string(encoded) != `{"status":"clear"}` {
		t.Fatalf("default wire changed: %s %v", encoded, err)
	}
	assessment, err = resourcemonitor.NewChecker(resourceadmission.GuardPolicy{DisableCPU: true, DisableMemory: true}).Check(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	WriteHuman(&output, Project(&assessment, nil))
	if output.String() != "resource_admission=clear\nresource_disabled_guards=cpu,memory\n" {
		t.Fatalf("human opt-out evidence=%q", output.String())
	}
}
