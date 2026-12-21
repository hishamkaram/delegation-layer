package request_test

import (
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract/internal/testsupport/selectionfixture"
	schedulerequest "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/request"
)

func TestTeamRequestRoundTripKeepsRawChoicesAndCatalog(t *testing.T) {
	for _, selection := range []schedulerequest.Request{selectionfixture.Team(), {Auto: true, CanonicalCwd: "/work/repository", Team: selectionfixture.Team().Team}} {
		encoded, err := schedulerequest.MarshalRequest(selection)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := schedulerequest.DecodeRequest(encoded)
		if err != nil || !reflect.DeepEqual(decoded, selection) || !schedulerequest.Equal(decoded, selection) {
			t.Fatalf("Team round trip = %+v, %v; want %+v", decoded, err, selection)
		}
		if decoded.Provider != "" || decoded.Config.Permission != "" || decoded.Config.Budget != "" || decoded.Config.Effort != "" {
			t.Fatalf("saved request acquired resolved defaults: %+v", decoded)
		}
	}
}

func TestTeamRequestRejectsUnpinnedOrInvalidSelection(t *testing.T) {
	for _, change := range []func(*schedulerequest.Request){
		func(r *schedulerequest.Request) { r.Team.CatalogID = "" },
		func(r *schedulerequest.Request) { r.Team.MemberID = "" },
		func(r *schedulerequest.Request) { r.Team.Team.Project = nil },
		func(r *schedulerequest.Request) { r.Provider, r.Auto = "codex:exec", true },
	} {
		request := selectionfixture.Team()
		change(&request)
		if encoded, err := schedulerequest.MarshalRequest(request); err == nil || encoded != nil {
			t.Errorf("invalid schedule selection encoded: %q, %v", encoded, err)
		}
	}
}
