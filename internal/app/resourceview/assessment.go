package resourceview

import (
	"fmt"
	"strings"

	diagnostictext "github.com/hishamkaram/delegation-layer/internal/app/diagnostic"
	taskresourcepressure "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/resourcepressure"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
)

// Resource admission statuses and warning codes on the public wire contract.
const (
	Clear    = "clear"
	Pressure = "pressure"
	Unknown  = "unknown"

	ObservationUnavailable = "resource_observation_unavailable"
	Advisory               = "resource_advisory"
)

// Response is the invocation-local resource check summary
// for a fresh admission. It is not durable and never changes the command's
// exit code, admission, liveness, publication, failure, or outcome by itself.
type Response struct {
	DisabledGuards []string     `json:"disabled_guards,omitempty"`
	Status         string       `json:"status"`
	Warnings       []Warning    `json:"warnings,omitempty"`
	Diagnostics    *Diagnostics `json:"diagnostics,omitempty"`
}

// Diagnostics carries optional bounded evidence. The
// assessment owns the values; this response only projects them to JSON.
type Diagnostics struct {
	HostCPU *HostCPUDiagnostics `json:"host_cpu,omitempty"`
}

// HostCPUDiagnostics exposes bounded evidence for a host CPU refusal.
type HostCPUDiagnostics struct {
	CounterUnit    string            `json:"counter_unit"`
	BusyThreshold  float64           `json:"busy_threshold"`
	RequiredStreak int               `json:"required_streak"`
	Intervals      []HostCPUInterval `json:"intervals"`
}

// HostCPUInterval describes one consumed sampling interval.
type HostCPUInterval struct {
	ElapsedMilliseconds int64    `json:"elapsed_ms"`
	BusyDelta           *float64 `json:"busy_delta,omitempty"`
	TotalDelta          *float64 `json:"total_delta,omitempty"`
	BusyFraction        *float64 `json:"busy_fraction,omitempty"`
	Classification      string   `json:"classification"`
	UnavailableReason   string   `json:"unavailable_reason,omitempty"`
}

// Warning is one bounded, sanitized resource observation
// warning. It carries no timestamps, process IDs, paths, or raw errors.
type Warning struct {
	Code       string `json:"code"`
	Metric     string `json:"metric,omitempty"`
	ReasonCode string `json:"reason_code"`
	Message    string `json:"message"`
}

func WriteHuman(output *strings.Builder, resource *Response) {
	if resource == nil {
		return
	}
	fmt.Fprintf(output, "resource_admission=%s\n", resource.Status)
	if len(resource.DisabledGuards) != 0 {
		fmt.Fprintf(output, "resource_disabled_guards=%s\n", strings.Join(resource.DisabledGuards, ","))
	}
	for _, warning := range resource.Warnings {
		fmt.Fprintf(output, "resource_warning code=%s reason_code=%s message=%s", warning.Code, warning.ReasonCode, warning.Message)
		if warning.Metric != "" {
			fmt.Fprintf(output, " metric=%s", warning.Metric)
		}
		output.WriteByte('\n')
	}
}

// Truncate applies the shared diagnostic truncation to each
// warning message of a copy, leaving the original response unchanged.
func Truncate(resource *Response, budget int) *Response {
	if resource == nil {
		return nil
	}
	candidate := *resource
	if resource.Warnings != nil {
		candidate.Warnings = append([]Warning(nil), resource.Warnings...)
		for i := range candidate.Warnings {
			candidate.Warnings[i].Message, _ = diagnostictext.Truncate(resource.Warnings[i].Message, budget)
		}
	}
	return &candidate
}

// Project projects one invocation-local assessment. A nil
// assessment, for an existing task or an unchecked admission, adds nothing.
func Project(assessment *resourceadmission.Assessment, commandError error) *Response {
	if assessment == nil {
		return nil
	}
	response := &Response{Status: string(assessment.Status()), DisabledGuards: assessment.DisabledGuards()}
	pressure, refused := taskresourcepressure.ResourcePressureRefusal(commandError)
	if cpu := assessment.HostCPUDiagnostics(); cpu != nil && refused && pressure.Metric == resourceadmission.MetricHostCPU {
		host := &HostCPUDiagnostics{
			CounterUnit: string(cpu.CounterUnit), BusyThreshold: cpu.BusyThreshold, RequiredStreak: cpu.RequiredStreak,
		}
		for _, interval := range cpu.Intervals {
			host.Intervals = append(host.Intervals, HostCPUInterval{
				ElapsedMilliseconds: interval.ElapsedMilliseconds,
				BusyDelta:           interval.BusyDelta, TotalDelta: interval.TotalDelta, BusyFraction: interval.BusyFraction,
				Classification: string(interval.Classification), UnavailableReason: string(interval.UnavailableReason),
			})
		}
		response.Diagnostics = &Diagnostics{HostCPU: host}
	}
	for _, unavailable := range assessment.Unavailable() {
		response.Warnings = append(response.Warnings, Warning{
			Code: ObservationUnavailable, Metric: string(unavailable.Metric), ReasonCode: string(unavailable.Reason),
			Message: "This resource metric could not be observed, so it did not limit admission.",
		})
	}
	for _, advisory := range assessment.Advisories() {
		response.Warnings = append(response.Warnings, Warning{
			Code: Advisory, Metric: string(resourceadmission.MetricCgroupMemory), ReasonCode: string(advisory),
			Message: "The execution cgroup is near its memory.high throttle point; this does not limit admission.",
		})
	}
	return response
}
