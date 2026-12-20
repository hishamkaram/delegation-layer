package pressureexpect

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/resourceview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
)

func Memory(t *testing.T, response controlresponse.Envelope, taskRecord, nextAction string, retryAfter int) {
	t.Helper()
	failure := response.Failure
	if response.TaskRecord != taskRecord || failure == nil || failure.Code != "resource_pressure" || failure.Stage != "check-resources" ||
		failure.ReasonCode != "host_memory_critical" || failure.NextAction != nextAction || failure.RetryAfterSeconds != retryAfter {
		t.Fatalf("resource refusal guidance = record %q failure %+v", response.TaskRecord, failure)
	}
	if !strings.Contains(response.Error, "resource pressure was confirmed. Pressure: host_memory (critical).") {
		t.Fatalf("resource refusal error = %q", response.Error)
	}
	resource := response.ResourceAdmission
	if resource == nil || resource.Status != resourceview.Pressure || len(resource.Warnings) != 1 ||
		resource.Warnings[0].Code != resourceview.ObservationUnavailable || resource.Warnings[0].Metric != "host_cpu" || resource.Warnings[0].ReasonCode != "deadline" {
		t.Fatalf("resource refusal metadata = %+v", resource)
	}
}

func CPU(t *testing.T, response controlresponse.Envelope) {
	t.Helper()
	if response.TaskRecord != "not_created" || response.SchemaVersion != 1 || response.Failure == nil ||
		response.Failure.Code != "resource_pressure" || response.Failure.Stage != "check-resources" ||
		response.Failure.ReasonCode != "host_cpu_sustained" || response.Failure.NextAction != "retry_later" || response.Failure.RetryAfterSeconds != 30 {
		t.Fatalf("CPU evidence changed refusal guidance: record=%s failure=%+v", response.TaskRecord, response.Failure)
	}
	if !strings.Contains(response.Error, "Pressure: host_cpu (sustained).") || response.ResourceAdmission == nil ||
		response.ResourceAdmission.Diagnostics == nil || response.ResourceAdmission.Diagnostics.HostCPU == nil ||
		len(response.ResourceAdmission.Diagnostics.HostCPU.Intervals) != 3 {
		t.Fatalf("CPU refusal lost its cause/evidence: error=%q resource=%+v", response.Error, response.ResourceAdmission)
	}
}
