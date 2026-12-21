package startupfixture

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/originfixture"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func StartupIntentFixture(t *testing.T) infrastartup.StartupIntent {
	t.Helper()
	origin := originfixture.TestOrigin(t)
	inputs := infrastartup.StartupInputs{
		Kind: infrastartup.StartupRootOwner, Root: origin.Root(), RootID: origin.RootID(),
		RootDevice: 23, RootInode: 41,
		BootID: "linux:11111111-2222-3333-4444-555555555555",
		Artifacts: infrastartup.Artifacts{
			Runner: filepath.Join(origin.Root(), "runner"),
		},
		Context: infralaunch.LaunchContextReference{SHA256: strings.Repeat("d", 64)},
	}
	digest, err := inputs.Digest()
	if err != nil {
		t.Fatal(err)
	}
	// These values prove record policy only. No live process or artifact authority
	// is claimed by this pure fixture.
	return infrastartup.StartupIntent{
		Protocol: infraprotocol.RecordProtocolVersion, Sequence: 1, Epoch: originfixture.OriginTestRootID,
		Inputs: inputs, InputsSHA256: digest,
		AcceptedAt: "2026-11-03T00:00:00Z", Deadline: "2026-11-03T00:00:30Z",
	}
}
