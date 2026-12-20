package startup_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupfixture"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func ownerRecordFixture(t *testing.T) (infrastartup.StartupIntent, infrastartup.StartupAssumption, infrastartup.OwnerPublication) {
	t.Helper()
	intent := startupfixture.StartupIntentFixture(t)
	ref, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		t.Fatal(err)
	}
	assumption := infrastartup.StartupAssumption{
		Startup: ref, Process: infrastartup.ProcessIdentity{PID: 7, StartToken: "fixture:7"},
		UID: 1000, AssumedAt: "2026-11-03T00:00:29.999999999Z",
	}
	digest, err := assumption.Digest(intent)
	if err != nil {
		t.Fatal(err)
	}
	publication := infrastartup.OwnerPublication{
		Protocol: infraprotocol.RecordProtocolVersion, Startup: ref, AssumptionSHA256: digest,

		Endpoint: infrastartup.EndpointIdentity{
			Path:         infrastartup.OwnerEndpointPath(intent.Inputs.Root, intent.Sequence),
			DirectoryDev: intent.Inputs.RootDevice, DirectoryInode: intent.Inputs.RootInode, SocketInode: 24,
		},
	}
	return intent, assumption, publication
}

func TestOwnerPublicationBindsOriginalAssumption(t *testing.T) {
	intent, assumption, publication := ownerRecordFixture(t)
	if err := publication.Validate(intent, assumption); err != nil {
		t.Fatal(err)
	}
	digest, err := publication.Digest(intent, assumption)
	if err != nil || taskdigest.ValidateSHA256(digest) != nil {
		t.Fatalf("publication digest: %v", err)
	}
	for _, changeProcess := range []bool{false, true} {
		changed := assumption
		if changeProcess {
			changed.Process.PID++
		} else {
			changed.UID++
		}
		if err = publication.Validate(intent, changed); !errors.Is(err, infraorigin.ErrIdentity) {
			t.Fatalf("changed child identity accepted: %v", err)
		}
	}
}

func TestOwnerPublicationRefusesInvalidReferences(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(*infrastartup.OwnerPublication)
	}{
		{"protocol", func(p *infrastartup.OwnerPublication) { p.Protocol++ }},
		{"sequence", func(p *infrastartup.OwnerPublication) { p.Startup.Sequence++ }},
		{"epoch", func(p *infrastartup.OwnerPublication) { p.Startup.Epoch = strings.Repeat("e", 32) }},
		{"intent", func(p *infrastartup.OwnerPublication) { p.Startup.IntentSHA256 = strings.Repeat("e", 64) }},
		{"assumption", func(p *infrastartup.OwnerPublication) { p.AssumptionSHA256 = strings.Repeat("e", 64) }},
		{"endpoint", func(p *infrastartup.OwnerPublication) { p.Endpoint.Path = "relative" }},
		{"legacy-fixed-endpoint", func(p *infrastartup.OwnerPublication) {
			p.Endpoint.Path = filepath.Join(filepath.Dir(p.Endpoint.Path), ".i")
		}},
		{"other-sequence-endpoint", func(p *infrastartup.OwnerPublication) {
			p.Endpoint.Path = filepath.Join(filepath.Dir(p.Endpoint.Path), "0000000000002")
		}},
		{"noncanonical-short-sequence", func(p *infrastartup.OwnerPublication) {
			p.Endpoint.Path = filepath.Join(filepath.Dir(p.Endpoint.Path), "000000000001")
		}},
		{"foreign-root-endpoint", func(p *infrastartup.OwnerPublication) {
			p.Endpoint.Path = infrastartup.OwnerEndpointPath(t.TempDir(), 1)
		}},
		{"endpoint-directory-device", func(p *infrastartup.OwnerPublication) { p.Endpoint.DirectoryDev++ }},
		{"endpoint-directory-inode", func(p *infrastartup.OwnerPublication) { p.Endpoint.DirectoryInode++ }},
		{"endpoint-inode", func(p *infrastartup.OwnerPublication) { p.Endpoint.SocketInode = 0 }},
	} {
		t.Run(test.name, func(t *testing.T) {
			intent, assumption, publication := ownerRecordFixture(t)
			test.mutate(&publication)
			if err := publication.Validate(intent, assumption); !errors.Is(err, infraorigin.ErrIdentity) {
				t.Fatalf("invalid publication accepted: %v", err)
			}
		})
	}
}

func TestStartupAssumptionRefusesExpiredOrInvalidChild(t *testing.T) {
	intent, assumption, _ := ownerRecordFixture(t)
	assumption.AssumedAt = intent.Deadline
	if err := assumption.Validate(intent); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("expired intent assumed: %v", err)
	}
	assumption.AssumedAt = "2026-11-03T00:00:01Z"
	assumption.Process.PID = 0
	if err := assumption.Validate(intent); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("invalid child assumed: %v", err)
	}
}

func TestStartupReferenceRetainsBootAndDeadline(t *testing.T) {
	intent := startupfixture.StartupIntentFixture(t)
	ref, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		t.Fatal(err)
	}
	for _, changeBoot := range []bool{false, true} {
		changed := intent
		if changeBoot {
			changed.Inputs.BootID = "linux:11111111-2222-3333-4444-666666666666"
			changed.InputsSHA256, err = changed.Inputs.Digest()
			if err != nil {
				t.Fatal(err)
			}
		} else {
			changed.Deadline = "2026-11-03T00:01:00Z"
		}
		if err = ref.ValidateIntent(changed); !errors.Is(err, infraorigin.ErrIdentity) {
			t.Fatalf("changed original attempt accepted: %v", err)
		}
	}
}

func TestOwnerPublicationEndpointBindsFullIntentSequence(t *testing.T) {
	intent, assumption, publication := ownerRecordFixture(t)
	intent.Sequence = 2
	reference, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		t.Fatal(err)
	}
	assumption.Startup, publication.Startup = reference, reference
	publication.AssumptionSHA256, err = assumption.Digest(intent)
	if err != nil {
		t.Fatal(err)
	}
	if err = publication.Validate(intent, assumption); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("prior sequence endpoint accepted: %v", err)
	}
	publication.Endpoint.Path = filepath.Join(intent.Inputs.Root, "0000000000002")
	if err = publication.Validate(intent, assumption); err != nil {
		t.Fatalf("exact second sequence endpoint refused: %v", err)
	}
}

func TestOwnerPublicationRefusesCaseAlias(t *testing.T) {
	intent, assumption, publication := ownerRecordFixture(t)
	intent.Sequence = 10
	reference, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		t.Fatal(err)
	}
	assumption.Startup, publication.Startup = reference, reference
	publication.AssumptionSHA256, err = assumption.Digest(intent)
	if err != nil {
		t.Fatal(err)
	}
	publication.Endpoint.Path = filepath.Join(intent.Inputs.Root, "000000000000a")
	if err = publication.Validate(intent, assumption); err != nil {
		t.Fatal(err)
	}
	publication.Endpoint.Path = filepath.Join(intent.Inputs.Root, "000000000000A")
	if err = publication.Validate(intent, assumption); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("uppercase endpoint alias accepted: %v", err)
	}
}
