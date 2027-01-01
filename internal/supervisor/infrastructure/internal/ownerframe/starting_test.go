package ownerframe_test

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"testing"

	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/wirefixture"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
)

func TestOwnerStartingReplyIsOnlyAboutAnotherRoot(t *testing.T) {
	for _, action := range []ownerframe.OwnerAction{
		ownerframe.OwnerStatus, ownerframe.OwnerEnsureOwn, ownerframe.OwnerEnsureOther, ownerframe.OwnerRecoverSaved, ownerframe.OwnerPrepareContinuation,
		ownerframe.OwnerMigrateOwn, ownerframe.OwnerRuntimeRestart, ownerframe.OwnerRuntimeRestartPreflight,
	} {
		t.Run(string(action), func(t *testing.T) {
			reply := ownerframe.ReplyFor(wirefixture.PreparationSubject(action), ownerframe.OwnerBusy)
			if err := ownerframe.WriteOwnerFrame(io.Discard, reply); err != nil {
				t.Fatalf("busy reply fixture: %v", err)
			}
			reply.Code = ownerframe.OwnerStarting
			var wire bytes.Buffer
			err := ownerframe.WriteOwnerFrame(&wire, reply)
			if action != ownerframe.OwnerEnsureOther {
				if !errors.Is(err, infraorigin.ErrIdentity) {
					t.Fatalf("%s reported another command's start: %v", action, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got, readErr := ownerframe.ReadOwnerFrame[ownerframe.OwnerReply](bufio.NewReader(&wire)); readErr != nil || got != reply {
				t.Fatalf("reply changed on the wire: %v", readErr)
			}
		})
	}
}

func TestOwnerStartingReplyCarriesNoResult(t *testing.T) {
	starting := ownerframe.ReplyFor(wirefixture.PreparationSubject(ownerframe.OwnerEnsureOther), ownerframe.OwnerStarting)
	for name, change := range map[string]func(*ownerframe.OwnerReply){
		"startup":     func(r *ownerframe.OwnerReply) { r.Startup = r.OwnerRef },
		"result":      func(r *ownerframe.OwnerReply) { r.Startup, r.InitialResultFor = r.OwnerRef, r.OwnerRef },
		"disposition": func(r *ownerframe.OwnerReply) { r.Disposition.Kind = infradisposition.DispositionWarmReuse },
		"failure":     func(r *ownerframe.OwnerReply) { r.Failure.Causes = infrapreparation.PreparationCauseLockBusy },
	} {
		t.Run(name, func(t *testing.T) {
			reply := starting
			change(&reply)
			if err := ownerframe.WriteOwnerFrame(io.Discard, reply); !errors.Is(err, infraorigin.ErrIdentity) {
				t.Fatalf("starting reply carried a %s: %v", name, err)
			}
		})
	}
}
