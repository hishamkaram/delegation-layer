package componentfixture

import (
	"context"
	"errors"
	"net"
	"slices"
	"testing"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

// The fixture owns completion custody and the release-only projection. The
// optional reader is observed after every original completion, never as a
// replacement for Done or as a source of command diagnostics.
type Completion struct {
	Done         <-chan struct{}
	ReleaseFault func() error
}

// Data permission gates removal only. Independently owned finite children,
// their original Waits, endpoint loops and handles are always settled first.
func (f *Owner) CleanupFinite(t *testing.T, validate func(context.Context) error, workErr error) {
	t.Helper()
	f.closeOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), CleanupTimeout)
		defer cancel()
		f.closeErr = f.CloseOwned(ctx, validate, workErr)
	})
	if f.closeErr != nil {
		t.Errorf("retained public continuation namespace %s: %v", f.base, f.closeErr)
	}
}

func (f *Owner) CloseOwned(ctx context.Context, validate func(context.Context) error, workErr error, extra ...Completion) error {
	dataErr := validate(ctx)
	finiteErr := f.CloseFinite(ctx, workErr, extra...)
	if err := errors.Join(dataErr, finiteErr); err != nil {
		return err
	}
	return f.remove()
}

func (f *Owner) CloseFinite(ctx context.Context, workErr error, extra ...Completion) (resultErr error) {
	f.mu.Lock()
	f.closing = true
	f.mu.Unlock()
	// Every partial setup client was retained before checking Bind's error.
	// CloseAfterPending synchronously settles the complete public work graph.
	for _, client := range f.clients {
		resultErr = errors.Join(resultErr, client.CloseAfterPending(workErr))
	}
	completions := slices.Clone(extra)
	for _, pending := range f.pending {
		completions = append(completions, Completion{Done: pending})
	}
	completions = append(completions, publicContinuationCommandCompletions(workErr)...)
	for _, wait := range f.DaemonWaits() {
		completions = append(completions, Completion{Done: wait.done})
	}
	for _, completion := range completions {
		select {
		case <-completion.Done:
		case <-ctx.Done():
			resultErr = errors.Join(resultErr, ctx.Err())
		}
	}
	resultErr = errors.Join(resultErr, f.closeEndpoints(ctx))
	// Historical result errors do not retain borrowers. Actual unfinished
	// children do, even after the observer's finite cleanup context expires.
	for _, completion := range completions {
		select {
		case <-completion.Done:
		default:
			return errors.Join(resultErr, errors.New("finite child completion unresolved; borrowers retained"))
		}
	}
	// Completion retires usable custody; release failure remains authoritative
	// for path removal even when independently safe borrowers can now close.
	for _, completion := range completions {
		if completion.ReleaseFault != nil {
			resultErr = errors.Join(resultErr, completion.ReleaseFault())
		}
	}
	for _, td := range f.tasks {
		resultErr = errors.Join(resultErr, td.Close())
	}
	if f.store != nil {
		resultErr = errors.Join(resultErr, f.store.Close())
	}
	if f.rootDirectory != nil {
		err := f.rootDirectory.Close()
		resultErr = errors.Join(resultErr, err)
		if err == nil {
			f.rootDirectory = nil
		}
	}
	return resultErr
}

func (f *Owner) closeEndpoints(ctx context.Context) (resultErr error) {
	for _, endpoint := range f.endpoints {
		if endpoint.listener == nil {
			continue
		}
		err := endpoint.listener.Close()
		if !errors.Is(err, net.ErrClosed) {
			resultErr = errors.Join(resultErr, err)
		}
		select {
		case <-endpoint.done:
		case <-ctx.Done():
			resultErr = errors.Join(resultErr, ctx.Err())
		}
	}
	return resultErr
}

// Adapt actual producer types; BootstrapCleanupError.Err includes command
// diagnostics, so only its Unwrap release projection belongs in this port.
func publicContinuationCommandCompletions(err error) []Completion {
	completions := collectPublicContinuationCommandCompletions(err)
	// errors.As also sees owners through wrappers. Keep one completion and
	// release observation per authoritative owner when walking all join arms.
	seen := make(map[<-chan struct{}]bool)
	var unique []Completion
	for _, completion := range completions {
		if seen[completion.Done] {
			continue
		}
		seen[completion.Done] = true
		unique = append(unique, completion)
	}
	return unique
}

func collectPublicContinuationCommandCompletions(err error) []Completion {
	if err == nil {
		return nil
	}
	var completions []Completion
	var owner *pueue.BootstrapCleanupError
	if errors.As(err, &owner) {
		completions = append(completions, Completion{Done: owner.Done(), ReleaseFault: func() error {
			releaseErr := owner.Unwrap()
			if prooferr.AllErrorCauses(releaseErr, func(cause error) bool { return errors.Is(cause, queueprotocol.ErrInFlight) }) {
				return nil
			}
			return releaseErr
		}})
	}
	var inFlight *pueue.InFlightError
	if errors.As(err, &inFlight) && inFlight.Pending != nil {
		completions = append(completions, Completion{Done: inFlight.Pending.Done()})
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, child := range joined.Unwrap() {
			completions = append(completions, collectPublicContinuationCommandCompletions(child)...)
		}
	} else if wrapped, ok := err.(interface{ Unwrap() error }); ok {
		completions = append(completions, collectPublicContinuationCommandCompletions(wrapped.Unwrap())...)
	}
	return completions
}
