package ownerframe_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/wirefixture"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
)

func TestUpgradeWireMatchesIndependentV5Fixture(t *testing.T) {
	legacy := wirefixture.OwnerRequestFixture()
	request := ownerframe.OwnerUpgradeRequest{
		Protocol: 5, RootID: legacy.RootID, Owner: legacy.Owner, PublicationSHA256: legacy.PublicationSHA256,
		Client: legacy.Client, Deadline: legacy.Deadline, Request: infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeStatus, Context: infralaunch.LaunchContextReference{SHA256: wirefixture.OwnerWireDigest}},
	}
	wire := `{"protocol":5,"root_id":"` + wirefixture.OwnerWireRoot + `","owner":{"sequence":1,"epoch":"` + wirefixture.OwnerWireRoot + `","intent_sha256":"` + wirefixture.OwnerWireDigest + `"},"publication_sha256":"` + wirefixture.OwnerWireDigest + `","client":{"pid":7,"start_token":"fixture:7"},"deadline":"2026-11-03T00:00:30Z","request":{"action":"upgrade-status","context":{"sha256":"` + wirefixture.OwnerWireDigest + `"}}}` + "\n"
	var output bytes.Buffer
	if err := ownerframe.WriteOwnerFrame(&output, request); err != nil {
		t.Fatal(err)
	}
	if output.String() != wire {
		t.Fatalf("v5 frame changed independently specified shape: %s", output.String())
	}
	decoded, err := ownerframe.DecodeOwnerFrame[ownerframe.OwnerUpgradeRequest]([]byte(wire))
	if err != nil || decoded != request {
		t.Fatalf("v5 fixture refused: %+v %v", decoded, err)
	}
	if _, err = ownerframe.DecodeOwnerFrame[ownerframe.OwnerRequest]([]byte(wire)); err == nil {
		t.Fatal("v5 fixture aliased a legacy preparation request")
	}
	reply := ownerframe.UpgradeReply(request, infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeOK, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}})
	output.Reset()
	if err = ownerframe.WriteOwnerFrame(&output, reply); err != nil {
		t.Fatal(err)
	}
	replyWire := strings.TrimSuffix(wire, "}\n") + `,"outcome":{"condition":"ok","preflight":{"state":"passed"}}}` + "\n"
	if output.String() != replyWire {
		t.Fatalf("v5 status reply changed independent golden: %s", output.String())
	}
}
