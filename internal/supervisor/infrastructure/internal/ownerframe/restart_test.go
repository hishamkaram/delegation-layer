package ownerframe_test

import (
	"bufio"
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/wirefixture"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func TestRuntimeRestartWireReportsClosureWithoutFakeReady(t *testing.T) {
	from := wirefixture.OwnerRequestFixture().Owner
	reply := wirefixture.OwnerReplyFixture()
	reply.Action, reply.RestartFrom, reply.Startup = ownerframe.OwnerRuntimeRestart, from, from
	reply.Target = infraorigin.Record{Root: "/accepted-root", RootID: reply.RootID}
	reply.RuntimeRestart = infrarestart.RuntimeRestartReport{From: from, Phase: infrarestart.RuntimeRestartDaemonClosed}
	if err := reply.Validate(); err != nil {
		t.Fatal(err)
	}
	if reply.Disposition != (infradisposition.Disposition{}) {
		t.Fatal("quiescence fabricated a started/ready disposition")
	}
	changed := reply
	changed.RuntimeRestart.From.Epoch = strings.Repeat("f", 32)
	if err := changed.Validate(); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("reply changed original restart identity: %v", err)
	}
	request := wirefixture.OwnerRequestFixture()
	request.Action, request.RestartFrom = ownerframe.OwnerRuntimeRestart, from
	changed = reply
	changed.RestartFrom.Epoch = strings.Repeat("f", 32)
	if changed.MatchesRequestedSubject(request) {
		t.Fatal("reply binding ignored restart identity")
	}
}

func restartDispositionReply(phase infrarestart.RuntimeRestartPhase) ownerframe.OwnerReply {
	reply := wirefixture.OwnerReplyFixture()
	from := reply.OwnerRef
	reply.Action, reply.RestartFrom = ownerframe.OwnerRuntimeRestart, from
	reply.Target = infraorigin.Record{Root: "/accepted-root", RootID: reply.RootID}
	reply.Code = ownerframe.OwnerPending
	reply.RuntimeRestart = infrarestart.RuntimeRestartReport{From: from, Phase: phase}
	if phase == infrarestart.RuntimeRestartSuccessorAccepted || phase == infrarestart.RuntimeRestartReady {
		reply.OwnerRef = infrastartup.StartupReference{Sequence: 2, Epoch: strings.Repeat("b", 32), IntentSHA256: strings.Repeat("c", 64)}
		reply.RuntimeRestart.Successor = reply.OwnerRef
	}
	if phase == infrarestart.RuntimeRestartDaemonClosed || phase == infrarestart.RuntimeRestartReady {
		reply.Code = ownerframe.OwnerOK
	}
	reply.Startup = reply.OwnerRef
	return reply
}

func TestRuntimeRestartWireRefusesDispositionBeforeReady(t *testing.T) {
	for _, phase := range []infrarestart.RuntimeRestartPhase{infrarestart.RuntimeRestartRequested, infrarestart.RuntimeRestartShutdownPending, infrarestart.RuntimeRestartDaemonClosed, infrarestart.RuntimeRestartSuccessorAccepted} {
		t.Run(string(phase), func(t *testing.T) { assertRestartWireHasNoReadyDisposition(t, phase) })
	}
	for _, disposition := range []infradisposition.Disposition{{Kind: infradisposition.DispositionWarmReuse}, {Kind: infradisposition.DispositionStarted, Context: infralaunch.LaunchContextReference{SHA256: wirefixture.OwnerWireDigest}}} {
		reply := restartDispositionReply(infrarestart.RuntimeRestartReady)
		reply.Disposition = disposition
		var output bytes.Buffer
		if err := ownerframe.WriteOwnerFrame(&output, reply); err != nil {
			t.Fatalf("ready restart disposition was refused: %v", err)
		}
		decoded, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerReply](bufio.NewReader(&output))
		if err != nil || decoded != reply {
			t.Fatalf("ready restart wire changed: %+v %v", decoded, err)
		}
	}
}

func assertRestartWireHasNoReadyDisposition(t *testing.T, phase infrarestart.RuntimeRestartPhase) {
	t.Helper()
	base := restartDispositionReply(phase)
	if err := base.Validate(); err != nil {
		t.Fatalf("invalid phase fixture before adding disposition: %v", err)
	}
	for _, disposition := range []infradisposition.Disposition{{Kind: infradisposition.DispositionWarmReuse}, {Kind: infradisposition.DispositionStarted, Context: infralaunch.LaunchContextReference{SHA256: wirefixture.OwnerWireDigest}}} {
		reply := base
		reply.Disposition = disposition
		assertRestartWireRejectsReadyDisposition(t, reply)
		if err := reply.PreparationOutcome().Validate(); !errors.Is(err, infraorigin.ErrIdentity) {
			t.Errorf("non-ready verified observation accepted a ready disposition: phase=%s err=%v", phase, err)
		}
	}
}

func assertRestartWireRejectsReadyDisposition(t *testing.T, reply ownerframe.OwnerReply) {
	t.Helper()
	var output bytes.Buffer
	if err := ownerframe.WriteOwnerFrame(&output, reply); !errors.Is(err, infraorigin.ErrIdentity) || output.Len() != 0 {
		t.Errorf("restart sender emitted an unready disposition: report=%+v err=%v", reply.RuntimeRestart, err)
	}
	data, err := controlrecord.MarshalCanonical(reply)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerReply](bufio.NewReader(bytes.NewReader(append(data, '\n'))))
	if !errors.Is(err, infraorigin.ErrIdentity) || decoded != (ownerframe.OwnerReply{}) {
		t.Errorf("restart receiver accepted an unready disposition: report=%+v err=%v", reply.RuntimeRestart, err)
	}
}

func TestRuntimeRestartWireRefusesReadyDispositionWithoutReport(t *testing.T) {
	base := restartDispositionReply(infrarestart.RuntimeRestartRequested)
	base.RuntimeRestart = infrarestart.RuntimeRestartReport{}
	if err := base.Validate(); err != nil {
		t.Fatalf("invalid pending fixture without disposition: %v", err)
	}
	for _, disposition := range []infradisposition.Disposition{{Kind: infradisposition.DispositionWarmReuse}, {Kind: infradisposition.DispositionStarted, Context: infralaunch.LaunchContextReference{SHA256: wirefixture.OwnerWireDigest}}} {
		reply := base
		reply.Disposition = disposition
		assertRestartWireRejectsReadyDisposition(t, reply)
	}
}
