package ownerframe_test

import (
	"bufio"
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/wirefixture"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
)

func TestOwnerPreparationSubjectsRoundTripAndRefuseMixedAuthority(t *testing.T) {
	for _, action := range []ownerframe.OwnerAction{ownerframe.OwnerEnsureOwn, ownerframe.OwnerEnsureOther, ownerframe.OwnerRecoverSaved, ownerframe.OwnerPrepareContinuation, ownerframe.OwnerRuntimeRestart} {
		t.Run(string(action), func(t *testing.T) {
			request := wirefixture.PreparationSubject(action)
			var wire bytes.Buffer
			if err := ownerframe.WriteOwnerFrame(&wire, request); err != nil {
				t.Fatal(err)
			}
			got, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerRequest](bufio.NewReader(&wire))
			if err != nil || got != request {
				t.Fatalf("selected subject changed: %v", err)
			}
			for _, kind := range []string{"source", "context", "target"} {
				changed := request
				switch kind {
				case "source":
					changed.Source = wirefixture.PreparationSubject(ownerframe.OwnerRecoverSaved).Source
					changed.Source.RootID = strings.Repeat("e", 32)
				case "context":
					changed.Context.SHA256 = "invalid"
				case "target":
					changed.Target = infraorigin.Record{Root: "relative", RootID: strings.Repeat("b", 32)}
				}
				if err := ownerframe.WriteOwnerFrame(&wire, changed); !errors.Is(err, infraorigin.ErrIdentity) {
					t.Fatalf("%s accepted mixed/invalid %s: %v", action, kind, err)
				}
			}
		})
	}
}
