package remotepressure

import (
	"errors"
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands"
	"github.com/hishamkaram/delegation-layer/internal/app/remoteexit"
	"github.com/hishamkaram/delegation-layer/internal/app/resourceview"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/pressure"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/wireenvelope"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
)

func (d *Destination) AssertRefusal(t *testing.T, response remoteprotocol.Response, err error) {
	t.Helper()
	if !errors.Is(err, remoteprotocol.ErrAcceptanceUnknown) || response.TaskRecord != "unknown" || response.Existing || response.Identity != d.Intent.Destination {
		t.Fatalf("pressure changed bound admission facts: %+v %v", response, err)
	}
	d.assertEnvelope(t, response)
	if code := remoteexit.Code("dispatch", remotecommands.Report{Remote: &response}, err); code != 3 {
		t.Fatalf("uncertain resource refusal exit%d", code)
	}
}

func (d *Destination) assertEnvelope(t *testing.T, response remoteprotocol.Response) {
	t.Helper()
	envelope := wireenvelope.Decode(t, response)
	if envelope.TaskID != d.Intent.TaskID || envelope.RootID != d.Store.RootID || envelope.TaskRecord != "unknown" || envelope.Failure == nil || envelope.Failure.Code != "resource_pressure" || envelope.Failure.ReasonCode != "host_cpu_sustained" || envelope.Failure.NextAction != "stop_and_report" || envelope.ResourceAdmission == nil || envelope.ResourceAdmission.Status != "pressure" {
		t.Fatalf("resource refusal envelope lost: %+v", envelope)
	}
	assertRemotePressureDiagnostics(t, envelope.ResourceAdmission.Diagnostics)
}

func assertRemotePressureDiagnostics(t *testing.T, diagnostics *resourceview.Diagnostics) {
	t.Helper()
	if diagnostics == nil {
		t.Fatal("remote envelope lost CPU diagnostic evidence")
	}
	// Literal fixture facts form the oracle; do not derive expected output from
	// the presentation mapper. This proves transport, not native CPU sampling.
	want := &resourceview.HostCPUDiagnostics{
		CounterUnit: "ticks", BusyThreshold: 0.95, RequiredStreak: 3,
		Intervals: []resourceview.HostCPUInterval{
			{ElapsedMilliseconds: 1000, BusyDelta: pressure.Number(95), TotalDelta: pressure.Number(100), BusyFraction: pressure.Number(0.95), Classification: "hot", UnavailableReason: ""},
			{ElapsedMilliseconds: 1002, BusyDelta: pressure.Number(198), TotalDelta: pressure.Number(200), BusyFraction: pressure.Number(0.99), Classification: "hot", UnavailableReason: ""},
			{ElapsedMilliseconds: 1001, BusyDelta: pressure.Number(297), TotalDelta: pressure.Number(300), BusyFraction: pressure.Number(0.99), Classification: "hot", UnavailableReason: ""},
		},
	}
	if !reflect.DeepEqual(diagnostics.HostCPU, want) {
		t.Fatalf("remote CPU evidence changed: got%+v want%+v", diagnostics.HostCPU, want)
	}
}
