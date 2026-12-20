package watch

import (
	"context"
	"encoding/json"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/remote"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
)

// Facts are derived only after the frontend's full envelope decoder.
type Facts struct {
	Error, Outcome, TimedOut, Interrupted, InteractionClosed, InteractionPending, Events, Pending bool
}
type EnvelopeInspector interface {
	Inspect(json.RawMessage) (Facts, error)
}

type Request struct {
	Command string
	After   uint64
	Watch   time.Duration
}

func Observe(ctx context.Context, a Request, inspector EnvelopeInspector, coordinator remote.Coordinator, reference *remote.Reference) (response remoteprotocol.Response, resultErr error) {
	if a.Watch <= 0 || a.Command == "status" {
		return coordinator.Observe(ctx, reference, remoteprotocol.Operation(a.Command), a.After, 0)
	}
	watchCtx, cancel := context.WithTimeout(ctx, a.Watch)
	defer cancel()
	deadline, ok := watchCtx.Deadline()
	if !ok {
		return response, remoteprotocol.ErrProtocol
	}
	roundTrip := 100 * time.Millisecond
	first := true
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return finishRemoteWatch(response, context.DeadlineExceeded)
		}
		wait := time.Duration(0)
		if !first {
			wait = min(max(remaining-2*roundTrip, 0), remoteprotocol.DefaultOperationTimeout)
		}
		first = false
		started := time.Now()
		observed, err := coordinator.Observe(watchCtx, reference, remoteprotocol.Operation(a.Command), a.After, int64(wait))
		if err != nil {
			if watchCtx.Err() != nil {
				return finishRemoteWatch(response, err)
			}
			return response, err
		}
		if wait == 0 {
			roundTrip = max(time.Since(started), 100*time.Millisecond)
		}
		response = observed
		if !pending(inspector, a.Command, response.Envelope) {
			return response, nil
		}
		if wait == 0 && !waitRemotePoll(watchCtx) {
			return finishRemoteWatch(response, watchCtx.Err())
		}
	}
}

func finishRemoteWatch(response remoteprotocol.Response, cause error) (remoteprotocol.Response, error) {
	if response.Version == remoteprotocol.ProtocolVersion {
		response.Diagnostics = append(response.Diagnostics, "observation_watch_expired")
		return response, nil
	}
	return response, cause
}

func waitRemotePoll(ctx context.Context) bool {
	timer := time.NewTimer(100 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func pending(inspector EnvelopeInspector, command string, data json.RawMessage) bool {
	if len(data) == 0 || inspector == nil {
		return false
	}
	facts, err := inspector.Inspect(data)
	if err != nil {
		return false
	}
	return observationPending(command, facts)
}

func observationPending(command string, facts Facts) bool {
	if facts.Error || facts.Outcome || facts.TimedOut || facts.Interrupted || facts.InteractionClosed || facts.InteractionPending {
		return false
	}
	if command == "events" && facts.Events {
		return false
	}
	return facts.Pending
}
