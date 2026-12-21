package scopefixture

import (
	"context"
	"slices"
	"sync"

	guardiantimeline "github.com/hishamkaram/delegation-layer/internal/guardian/internal/testsupport/timeline"
	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

type Scope struct {
	ref      lifetime.Ref
	timeline *guardiantimeline.Timeline

	mu                      sync.Mutex
	observeErr              error
	emptyResults            []bool
	emptyCalls              int
	pendingStartEmptyResult *bool
	pendingStartEmptyErr    error
	pendingStartEmptyCalls  int
	terminateCalls          int
	closeCalls              int
	destroyCalls            int
	blockEmptyCall          int
	emptyEntered            chan struct{}
	emptyRelease            <-chan bool
	terminateErr            error
	terminateErrors         []error
	releaseErrors           []error
	destroyErrors           []error
	bindErr                 error
	trackErr                error
}

func (s *Scope) Reference() lifetime.Ref {
	return s.ref
}

func (s *Scope) BindOwnerProcess() error {
	s.mu.Lock()
	err := s.bindErr
	s.mu.Unlock()
	if s.timeline != nil {
		s.timeline.Add("scope-bind-owner")
	}
	return err
}

func (s *Scope) TrackOwnerProcess(processidentity.ProcessRef) error {
	s.mu.Lock()
	err := s.trackErr
	s.mu.Unlock()
	if s.timeline != nil {
		s.timeline.Add("scope-track-worker")
	}
	return err
}

func (s *Scope) ObserveStarted(pid int) (launchidentity.LaunchRef, error) {
	s.mu.Lock()
	err := s.observeErr
	s.mu.Unlock()
	if err != nil {
		return launchidentity.LaunchRef{}, err
	}
	return launchidentity.NewLaunchRef(pid, "start-token", pid)
}

func (s *Scope) Terminate(ctx context.Context, _ []launchidentity.LaunchRef) error {
	if ctx == nil {
		return scopeerr.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	s.terminateCalls++
	err := s.terminateErr
	if len(s.terminateErrors) > 0 {
		err = s.terminateErrors[0]
		s.terminateErrors = s.terminateErrors[1:]
	}
	s.mu.Unlock()
	if s.timeline != nil {
		s.timeline.Add("scope-terminate")
	}
	return err
}

func (s *Scope) EmptyContext(ctx context.Context, _ []launchidentity.LaunchRef) (bool, error) {
	s.mu.Lock()
	s.emptyCalls++
	call := s.emptyCalls
	result := true
	if call <= len(s.emptyResults) {
		result = s.emptyResults[call-1]
	}
	block := call == s.blockEmptyCall
	entered := s.emptyEntered
	release := s.emptyRelease
	s.mu.Unlock()
	if block {
		close(entered)
		select {
		case result = <-release:
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	return result, nil
}

func (s *Scope) PendingStartEmptyContext(ctx context.Context) (bool, error) {
	if ctx == nil {
		return false, scopeerr.ErrNilContext
	}
	s.mu.Lock()
	s.pendingStartEmptyCalls++
	result := s.pendingStartEmptyResult
	err := s.pendingStartEmptyErr
	s.mu.Unlock()
	if err != nil {
		return false, err
	}
	if result == nil {
		return true, nil
	}
	return *result, nil
}

func (s *Scope) Release() error {
	s.mu.Lock()
	s.closeCalls++
	var err error
	if len(s.releaseErrors) > 0 {
		err = s.releaseErrors[0]
		s.releaseErrors = s.releaseErrors[1:]
	}
	s.mu.Unlock()
	if s.timeline != nil {
		s.timeline.Add("scope-release")
	}
	return err
}

func (s *Scope) DestroyEmpty() error {
	s.mu.Lock()
	s.destroyCalls++
	var err error
	if len(s.destroyErrors) > 0 {
		err = s.destroyErrors[0]
		s.destroyErrors = s.destroyErrors[1:]
	}
	s.mu.Unlock()
	if s.timeline != nil {
		s.timeline.Add("scope-destroy")
	}
	return err
}

func (s *Scope) Counts() (empty, terminate, close int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.emptyCalls, s.terminateCalls, s.closeCalls
}

func (s *Scope) DisposalCounts() (destroy, release int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.destroyCalls, s.closeCalls
}

func New(ref lifetime.Ref, timeline *guardiantimeline.Timeline) *Scope {
	return &Scope{ref: ref, timeline: timeline}
}

func (s *Scope) PendingCalls() (pending, terminated int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pendingStartEmptyCalls, s.terminateCalls
}

func (s *Scope) GateEmpty(call int, entered chan struct{}, release <-chan bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.blockEmptyCall, s.emptyEntered, s.emptyRelease = call, entered, release
}

func (s *Scope) SetTerminateErr(value error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.terminateErr = value
}

func (s *Scope) SetBindErr(value error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bindErr = value
}

func (s *Scope) SetTrackErr(value error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.trackErr = value
}

func (s *Scope) SetEmptyResults(value []bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.emptyResults = slices.Clone(value)
}

func (s *Scope) SetPendingStartEmptyErr(value error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pendingStartEmptyErr = value
}

func (s *Scope) SetPendingStartEmptyResult(value bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pendingStartEmptyResult = &value
}

func (s *Scope) SetTerminateErrors(value []error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.terminateErrors = slices.Clone(value)
}

func (s *Scope) SetReleaseErrors(value []error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.releaseErrors = slices.Clone(value)
}

func (s *Scope) SetDestroyErrors(value []error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.destroyErrors = slices.Clone(value)
}
