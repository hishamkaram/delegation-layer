package resourceview_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/resourceview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/pressure"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
)

func TestResourceCPUDiagnosticsOmissionPreservesOtherWireValues(t *testing.T) {
	for _, testCase := range []struct {
		name     string
		findings resourceadmission.Findings
	}{
		{name: "clear"},
		{name: "unknown", findings: resourceadmission.Findings{Unavailable: []resourceadmission.Unavailable{{Metric: resourceadmission.MetricHostCPU, Reason: resourceadmission.ReasonUnreadable}}}},
		{name: "memory refusal", findings: resourceadmission.Findings{Pressures: []resourceadmission.Pressure{{Metric: resourceadmission.MetricHostMemory, Basis: resourceadmission.BasisCritical}}}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			withEvidence := testCase.findings
			withEvidence.HostCPU = pressure.CPUFindings().HostCPU
			assessment := resourceadmission.NewAssessment(time.Now(), resourceadmission.Scope{}, withEvidence)
			plain := resourceadmission.NewAssessment(time.Now(), resourceadmission.Scope{}, testCase.findings)
			withResponse, plainResponse := controlresponse.New("dispatch"), controlresponse.New("dispatch")
			withResponse.ResourceAdmission, plainResponse.ResourceAdmission = resourceview.Project(&assessment, nil), resourceview.Project(&plain, nil)
			actual, err := responsejson.Encode(withResponse)
			if err != nil {
				t.Fatal(err)
			}
			expected, err := responsejson.Encode(plainResponse)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(actual, expected) || bytes.Contains(actual, []byte("diagnostics")) {
				t.Fatalf("non-CPU-confirmed wire changed: %s != %s", actual, expected)
			}
		})
	}
}

func TestResourceCPUDiagnosticsOmittedForPressureAssessmentWithoutRefusal(t *testing.T) {
	assessment := pressure.CPU()
	response := resourceview.Project(&assessment, nil)
	if response.Status != resourceview.Pressure || response.Diagnostics != nil {
		t.Fatalf("an assessment without a refused command exposed CPU refusal evidence: %+v", response)
	}
}
