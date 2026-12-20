package wire

import (
	"bufio"
	"bytes"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/installation"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
)

func TestHostWireStatusPreservesNativeRetryTimestamp(t *testing.T) {
	instant := time.Date(2026, time.November, 1, 13, 14, 15, 123, time.UTC)
	want := protocol.Status{
		State: "backoff", Epoch: "0123456789abcdef0123456789abcdef", Attempt: 7,
		NextRetryAt: &instant, Protocol: protocol.ProtocolVersion, BuildID: "build", Host: protocol.Identity{PID: 42, StartToken: "exact"},
	}
	var buffer bytes.Buffer
	if err := Write(&buffer, Response{Status: EncodeStatus(want)}); err != nil {
		t.Fatal(err)
	}
	var received Response
	if err := Read(bufio.NewReader(&buffer), &received); err != nil {
		t.Fatal(err)
	}
	status, err := received.Status.Value()
	if err != nil || status.NextRetryAt == nil || !status.NextRetryAt.Equal(instant) || status.Attempt != want.Attempt {
		t.Fatalf("retry status changed across private IPC: %+v %v", status, err)
	}
	received.Status.NextRetryAt = "invalid timestamp"
	if _, err = received.Status.Value(); err == nil {
		t.Fatal("untrusted retry timestamp accepted")
	}
}

func TestHostWireDecodeRetainsLifecycleReadinessWithoutInstallationReadiness(t *testing.T) {
	wire := EncodeStatus(protocol.Status{State: "ready", HostReady: true})
	if !wire.Ready {
		t.Fatal("legacy status lost lifecycle readiness")
	}
	status, err := wire.Value()
	if err != nil || !status.HostReady || status.Ready || status.Health != nil {
		t.Fatalf("unverified wire reply claimed public readiness: %+v %v", status, err)
	}
	observed := protocol.ApplyInstallationHealth(status, installation.Health{State: "available"})
	if !observed.HostReady || !observed.Ready {
		t.Fatalf("available installation lost lifecycle readiness: %+v", observed)
	}
}
