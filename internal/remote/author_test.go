package remote

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	peercheck "github.com/hishamkaram/delegation-layer/internal/remote/capability"
	"github.com/hishamkaram/delegation-layer/internal/remote/internal/testsupport/remotetest"
	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/author"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func labelledControl(label string) protocol.Control {
	id := strings.Repeat("d", 32)
	return protocol.Control{ID: id, Message: &taskinteraction.InteractionMessage{ID: id, Kind: "steer", Text: "guidance", Author: label}}
}

// destination answers as a machine of this release, or of the previous one,
// and records the authors it was sent.
func destination(current bool, sent *[]string) Coordinator {
	return Coordinator{Exchange: exchangeFunc(func(_ context.Context, request protocol.Request) (protocol.Response, error) {
		response := remotetest.ResponseFor(request)
		if request.Operation == protocol.Hello {
			if current {
				response.Capabilities = []string{peercheck.InteractionVersionCapability, peercheck.UnansweredReplyCapability}
			}
			return response, nil
		}
		*sent = append(*sent, request.Control.Message.Author)
		return response, nil
	})}
}

func TestAuthorReachesOnlyADestinationThatReadsIt(t *testing.T) {
	for _, test := range []struct {
		name     string
		current  bool
		want     string
		reported bool
	}{
		{name: "this release", current: true, want: "lead"},
		{name: "previous release", reported: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			reference, _ := testReference(t)
			var sent []string
			control := labelledControl("lead")
			for range 2 {
				response, err := destination(test.current, &sent).Control(t.Context(), reference, protocol.Steer, control)
				if err != nil || slices.Contains(response.Diagnostics, author.NotRecorded) != test.reported {
					t.Fatalf("diagnostics = %v, error = %v", response.Diagnostics, err)
				}
			}
			if !slices.Equal(sent, []string{test.want, test.want}) {
				t.Fatalf("sent authors = %q", sent)
			}
			if control.Message.Author != "lead" {
				t.Fatal("sending changed the caller's message")
			}
			_, err := destination(test.current, &sent).Control(t.Context(), reference, protocol.Steer, labelledControl("person"))
			if !errors.Is(err, protocol.ErrConflict) || len(sent) != 2 {
				t.Fatalf("another author reused the ID: %v, sent %d", err, len(sent))
			}
		})
	}
}

// A control saved before authors existed is repeated exactly as it was sent.
func TestControlSavedByThePreviousReleaseIsRepeatedWithoutAnAuthor(t *testing.T) {
	reference, _ := testReference(t)
	if _, err := reference.SaveControl(t.Context(), protocol.Steer, labelledControl("")); err != nil {
		t.Fatal(err)
	}
	var sent []string
	if _, err := destination(true, &sent).Control(t.Context(), reference, protocol.Steer, labelledControl(author.CLI)); err != nil || !slices.Equal(sent, []string{""}) {
		t.Fatalf("repeat sent %q, %v", sent, err)
	}
	if _, err := destination(true, &sent).Control(t.Context(), reference, protocol.Steer, labelledControl("lead")); !errors.Is(err, protocol.ErrConflict) {
		t.Fatalf("a chosen author matched an unlabelled control: %v", err)
	}
}

// The labelled record is a proven mismatch; the unlabelled one that would match
// could not be proven. That is uncertainty, repeated as the same control.
func TestUnprovenControlOfThePreviousReleaseIsNotAConflict(t *testing.T) {
	reference, store := testReference(t)
	if _, err := reference.SaveControl(t.Context(), protocol.Steer, labelledControl("")); err != nil {
		t.Fatal(err)
	}
	fault := &controlJournalFault{journal: filepath.Join(store.Root, "remote-refs", remotetest.BriefIntent().TaskID), armed: true, allowed: 1}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	if _, err := reference.SaveControl(t.Context(), protocol.Steer, labelledControl(author.CLI)); !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, protocol.ErrConflict) || fault.refused != 1 {
		t.Fatalf("unproven repeat = %v after %d refused proofs; want uncertainty without conflict", err, fault.refused)
	}
	fault.armed = false
	if _, err := reference.SaveControl(t.Context(), protocol.Steer, labelledControl(author.CLI)); err != nil {
		t.Fatalf("proven repeat = %v; want acceptance", err)
	}
}
