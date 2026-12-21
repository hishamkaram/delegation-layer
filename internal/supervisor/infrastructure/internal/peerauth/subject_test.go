package peerauth

import (
	"errors"
	"strings"
	"testing"

	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/authfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/wirefixture"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
)

func TestOwnerReplyBindsSelectedContextAndExactCanonicalLocators(t *testing.T) {
	fixture := authfixture.New(t)
	for _, action := range []ownerframe.OwnerAction{ownerframe.OwnerEnsureOwn, ownerframe.OwnerRecoverSaved, ownerframe.OwnerPrepareContinuation} {
		request := wirefixture.PreparationSubject(action)
		request.Owner, request.RootID, request.PublicationSHA256, request.Client = fixture.Request.Owner, fixture.Request.RootID, fixture.Request.PublicationSHA256, fixture.Request.Client
		if action == ownerframe.OwnerRecoverSaved || action == ownerframe.OwnerPrepareContinuation {
			request.Source.RootID = request.RootID
		}
		reply := ownerframe.OwnerReply{Protocol: request.Protocol, RootID: request.RootID, OwnerRef: request.Owner, PublicationSHA256: request.PublicationSHA256, Action: action, Target: infraorigin.Record{Root: fixture.Root, RootID: request.RootID}, Startup: request.Owner, Code: ownerframe.OwnerOK, Context: request.Context, Source: request.Source, Disposition: infradisposition.Disposition{Kind: infradisposition.DispositionStarted, Context: request.Context}}
		if err := Reply(fixture.Intent, fixture.Assumption, fixture.Publication, request, reply); err != nil {
			t.Fatal(err)
		}
		assertOwnerReplyLocatorBinding(t, fixture, request, reply)
		reply.Code = ownerframe.OwnerFault
		if err := reply.Validate(); err != nil {
			t.Fatalf("late failure lost started disposition: %v", err)
		}
		reply.Code, reply.Disposition = ownerframe.OwnerOK, infradisposition.Disposition{}
		if err := reply.Validate(); !errors.Is(err, infraorigin.ErrIdentity) {
			t.Fatalf("success without preparation observation accepted: %v", err)
		}
	}
}

func assertOwnerReplyLocatorBinding(t *testing.T, fixture *authfixture.Fixture, request ownerframe.OwnerRequest, reply ownerframe.OwnerReply) {
	t.Helper()
	for _, kind := range []string{"context", "source"} {
		changed := reply
		switch kind {
		case "context":
			changed.Context.SHA256 = strings.Repeat("d", 64)
		case "source":
			if request.Action != ownerframe.OwnerRecoverSaved && request.Action != ownerframe.OwnerPrepareContinuation {
				continue
			}
			changed.Source.BindingSHA256 = strings.Repeat("d", 64)
		}
		// The altered reply is independently valid. Refusal must come from
		// binding it to the original request, not malformed-value rejection.
		if err := changed.Validate(); err != nil {
			t.Fatal(err)
		}
		if err := Reply(fixture.Intent, fixture.Assumption, fixture.Publication, request, changed); !errors.Is(err, infraorigin.ErrIdentity) {
			t.Fatalf("%s changed %s accepted: %v", request.Action, kind, err)
		}
	}
}
