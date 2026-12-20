package watch

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/testsupport/referencefixture"
	"github.com/hishamkaram/delegation-layer/internal/remote"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
)

type expiringRemoteObservation struct{ calls int }

func (e *expiringRemoteObservation) Call(ctx context.Context, request remoteprotocol.Request) (remoteprotocol.Response, error) {
	e.calls++
	if e.calls > 1 {
		<-ctx.Done()
		return remoteprotocol.Response{}, ctx.Err()
	}
	return remoteprotocol.Response{Version: remoteprotocol.ProtocolVersion, Identity: *request.Expected, Envelope: []byte(`{"pending":{"kind":"publication"},"publication":"pending"}`)}, nil
}

func TestRemoteWatchExpiryRetainsValidatedPendingObservation(t *testing.T) {
	reference, _ := referencefixture.New(t)
	intent, err := reference.Intent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	exchange := &expiringRemoteObservation{}
	response, err := Observe(t.Context(), Request{Command: "collect", Watch: 250 * time.Millisecond}, pendingEnvelope{}, remote.Coordinator{Exchange: exchange}, reference)
	if err != nil {
		t.Fatalf("watch discarded validated pending observation: %v", err)
	}
	assertPendingWatchObservation(t, response, intent.Destination)
	// A validated response and its durable cache write can consume the watch
	// budget before the next poll. Poll count is not part of the watch contract.
	var expirations, cacheFailures int
	for _, diagnostic := range response.Diagnostics {
		switch diagnostic {
		case "observation_watch_expired":
			expirations++
		case "observation_cache_write_failed":
			cacheFailures++
		default:
			t.Fatalf("unexpected observation diagnostic %q", diagnostic)
		}
	}
	if expirations != 1 || cacheFailures > 1 {
		t.Fatalf("diagnostics=%v", response.Diagnostics)
	}
	cached, cacheErr := reference.LastObservation(t.Context())
	if errors.Is(cacheErr, os.ErrNotExist) && cacheFailures == 1 {
		return
	}
	if cacheErr != nil {
		t.Fatalf("read last observation: %v", cacheErr)
	}
	assertPendingWatchObservation(t, cached.Response, intent.Destination)
}

func assertPendingWatchObservation(t *testing.T, response remoteprotocol.Response, identity remoteprotocol.Identity) {
	t.Helper()
	const pendingEnvelopeJSON = `{"pending":{"kind":"publication"},"publication":"pending"}`
	if response.Version != remoteprotocol.ProtocolVersion || response.Identity != identity || string(response.Envelope) != pendingEnvelopeJSON || response.Failure != nil {
		t.Fatalf("watch changed validated pending observation: %+v", response)
	}
}

const (
	watchSequencePending  = `{"pending":{"kind":"publication"},"publication":"pending"}`
	watchSequenceTerminal = `{"outcome":{"verdict":"committed"},"publication":"committed"}`
)

type completingRemoteObservation struct {
	identity remoteprotocol.Identity
	calls    int
}

func (e *completingRemoteObservation) Call(_ context.Context, request remoteprotocol.Request) (remoteprotocol.Response, error) {
	e.calls++
	if request.Operation != remoteprotocol.Collect {
		return remoteprotocol.Response{}, remoteprotocol.ErrProtocol
	}
	var envelope string
	switch e.calls {
	case 1:
		envelope = watchSequencePending
	case 2:
		envelope = watchSequenceTerminal
	default:
		return remoteprotocol.Response{}, errors.New("unexpected poll after terminal observation")
	}
	return remoteprotocol.Response{Version: remoteprotocol.ProtocolVersion, Identity: e.identity, Envelope: []byte(envelope)}, nil
}

// The app adapter owns full envelope decoding; this port classifies only the
// two known wire fixtures needed to prove the watch's pending-to-terminal flow.
type sequenceWatchEnvelope struct{}

func (sequenceWatchEnvelope) Inspect(data json.RawMessage) (Facts, error) {
	switch string(data) {
	case watchSequencePending:
		return Facts{Pending: true}, nil
	case watchSequenceTerminal:
		return Facts{Outcome: true}, nil
	default:
		return Facts{}, remoteprotocol.ErrProtocol
	}
}

func TestRemoteWatchRepollsPendingUntilTerminalObservation(t *testing.T) {
	reference, _ := referencefixture.New(t)
	intent, err := reference.Intent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	exchange := &completingRemoteObservation{identity: intent.Destination}
	response, err := Observe(t.Context(), Request{Command: "collect", Watch: 30 * time.Second}, sequenceWatchEnvelope{}, remote.Coordinator{Exchange: exchange}, reference)
	if err != nil {
		t.Fatalf("watch did not reach terminal observation: %v", err)
	}
	if exchange.calls != 2 {
		t.Fatalf("watch stopped before terminal observation: calls=%d want=2", exchange.calls)
	}
	if response.Version != remoteprotocol.ProtocolVersion || response.Identity != intent.Destination || response.Failure != nil || string(response.Envelope) != watchSequenceTerminal {
		t.Fatalf("watch did not preserve terminal observation: %+v", response)
	}
	for _, diagnostic := range response.Diagnostics {
		if diagnostic == "observation_watch_expired" {
			t.Fatalf("terminal observation was reported as expired: %+v", response)
		}
	}
}

func TestRemoteWatchWithoutObservationPreservesFailure(t *testing.T) {
	_, err := finishRemoteWatch(remoteprotocol.Response{}, context.DeadlineExceeded)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("missing observation hid transport failure: %v", err)
	}
}

// Watch tests supply decoded facts; the app adapter separately proves full-envelope decoding.
type pendingEnvelope struct{}

func (pendingEnvelope) Inspect(json.RawMessage) (Facts, error) {
	return Facts{Pending: true}, nil
}

func TestWatchFactsStopAtTerminalOrInteractiveEvidence(t *testing.T) {
	for _, test := range []struct {
		name, command string
		facts         Facts
		want          bool
	}{
		{"pending", "collect", Facts{Pending: true}, true},
		{"error", "collect", Facts{Pending: true, Error: true}, false},
		{"outcome", "collect", Facts{Pending: true, Outcome: true}, false},
		{"timeout", "collect", Facts{Pending: true, TimedOut: true}, false},
		{"interrupted", "collect", Facts{Pending: true, Interrupted: true}, false},
		{"closed_interaction", "collect", Facts{Pending: true, InteractionClosed: true}, false},
		{"pending_interaction", "collect", Facts{Pending: true, InteractionPending: true}, false},
		{"events", "events", Facts{Pending: true, Events: true}, false},
		{"events_during_collection", "collect", Facts{Pending: true, Events: true}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := observationPending(test.command, test.facts); got != test.want {
				t.Fatalf("watch pending=%t want=%t", got, test.want)
			}
		})
	}
}
