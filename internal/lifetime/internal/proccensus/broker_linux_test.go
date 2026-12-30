//go:build linux

package proccensus

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/procstat"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestLinuxProcessCensusBrokerCoalescesTwoHundredConcurrentObservers(t *testing.T) {
	const observers = 200
	started := make(chan struct{})
	release := make(chan struct{})
	var scans atomic.Int32
	broker := New(func(ctx context.Context) ([]procstat.Record, error) {
		if scans.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
			return []procstat.Record{{PID: 42}}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})

	begin := make(chan struct{})
	var ready sync.WaitGroup
	ready.Add(observers)
	results := make(chan error, observers)
	for range observers {
		go func() {
			ready.Done()
			<-begin
			entries, err := broker.Observe(t.Context())
			if err == nil && (len(entries) != 1 || entries[0].PID != 42) {
				err = errors.New("shared census result changed")
			}
			results <- err
		}()
	}
	ready.Wait()
	close(begin)
	select {
	case <-started:
	case <-time.After(hanglimit.Duration):
		t.Fatal("process census did not start")
	}
	waitForLinuxCensusWaiters(t, broker, observers)
	close(release)
	for range observers {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if got := scans.Load(); got != 1 {
		t.Fatalf("concurrent process census scans = %d, want 1", got)
	}
	if _, err := broker.Observe(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := scans.Load(); got != 2 {
		t.Fatalf("completed process census was cached: scans=%d", got)
	}
}

func TestLinuxProcessCensusBrokerCancelsWhenLastObserverLeaves(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan struct{})
	broker := New(func(ctx context.Context) ([]procstat.Record, error) {
		close(started)
		<-ctx.Done()
		close(stopped)
		return nil, ctx.Err()
	})
	ctx, cancel := context.WithCancel(t.Context())
	result := make(chan error, 1)
	go func() {
		_, err := broker.Observe(ctx)
		result <- err
	}()
	<-started
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled observer error = %v", err)
	}
	select {
	case <-stopped:
	case <-time.After(hanglimit.Duration):
		t.Fatal("orphaned process census did not stop")
	}
}

func TestLinuxProcessCensusBrokerStartsFreshScanAfterLastObserverCancels(t *testing.T) {
	fixture := newLinuxProcessCensusCancellationFixture(t)
	fixture.cancelFirstObserver(t)
	fixture.assertFirstObserverLeft(t)
	fixture.startFreshObserver(t)
}

type linuxProcessCensusCancellationFixture struct {
	broker             *Broker
	firstStarted       chan struct{}
	firstCanceled      chan struct{}
	firstFinished      chan struct{}
	secondStarted      chan struct{}
	allowFirstExit     chan struct{}
	firstResult        chan error
	firstObserverDone  chan struct{}
	secondLaunched     chan struct{}
	secondObserverDone chan struct{}
	firstCancel        context.CancelFunc
	releaseFirstOnce   sync.Once
	scans              atomic.Int32
}

func newLinuxProcessCensusCancellationFixture(t *testing.T) *linuxProcessCensusCancellationFixture {
	t.Helper()
	fixture := &linuxProcessCensusCancellationFixture{
		firstStarted:       make(chan struct{}),
		firstCanceled:      make(chan struct{}),
		firstFinished:      make(chan struct{}),
		secondStarted:      make(chan struct{}),
		allowFirstExit:     make(chan struct{}),
		firstResult:        make(chan error, 1),
		firstObserverDone:  make(chan struct{}),
		secondLaunched:     make(chan struct{}),
		secondObserverDone: make(chan struct{}),
	}
	fixture.broker = New(func(ctx context.Context) ([]procstat.Record, error) {
		switch fixture.scans.Add(1) {
		case 1:
			close(fixture.firstStarted)
			<-ctx.Done()
			close(fixture.firstCanceled)
			<-fixture.allowFirstExit
			close(fixture.firstFinished)
			return nil, ctx.Err()
		case 2:
			close(fixture.secondStarted)
			return []procstat.Record{{PID: 43}}, nil
		default:
			return nil, errors.New("unexpected extra process census scan")
		}
	})
	firstContext, cancel := context.WithCancel(t.Context())
	fixture.firstCancel = cancel
	go func() {
		defer close(fixture.firstObserverDone)
		_, err := fixture.broker.Observe(firstContext)
		fixture.firstResult <- err
	}()
	t.Cleanup(func() { fixture.cleanup(t) })
	return fixture
}

func (fixture *linuxProcessCensusCancellationFixture) cancelFirstObserver(t *testing.T) {
	t.Helper()
	if !waitForLinuxProcessCensusSignal(fixture.firstStarted) {
		t.Fatal("first census scan did not start")
	}
	fixture.firstCancel()
	if err := <-fixture.firstResult; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled observer error = %v", err)
	}
	if !waitForLinuxProcessCensusSignal(fixture.firstCanceled) {
		t.Fatal("census scan did not observe cancellation")
	}
}

func (fixture *linuxProcessCensusCancellationFixture) assertFirstObserverLeft(t *testing.T) {
	t.Helper()
	fixture.broker.mu.Lock()
	active := fixture.broker.active
	fixture.broker.mu.Unlock()
	if active != nil {
		t.Fatal("canceled census remained joinable after its last observer left")
	}
}

func (fixture *linuxProcessCensusCancellationFixture) startFreshObserver(t *testing.T) {
	t.Helper()
	type censusResult struct {
		entries []procstat.Record
		err     error
	}
	secondResult := make(chan censusResult, 1)
	close(fixture.secondLaunched)
	go func() {
		defer close(fixture.secondObserverDone)
		entries, err := fixture.broker.Observe(t.Context())
		secondResult <- censusResult{entries: entries, err: err}
	}()
	if !waitForLinuxProcessCensusSignal(fixture.secondStarted) {
		t.Fatal("new observer did not start a fresh census")
	}
	result := <-secondResult
	if result.err != nil {
		t.Fatalf("fresh observer error = %v", result.err)
	}
	if len(result.entries) != 1 || result.entries[0].PID != 43 {
		t.Fatalf("fresh observer entries = %#v", result.entries)
	}
	fixture.releaseFirst()
	if !waitForLinuxProcessCensusSignal(fixture.firstFinished) {
		t.Fatal("canceled census did not finish")
	}
	<-fixture.firstObserverDone
	<-fixture.secondObserverDone
	if got := fixture.scans.Load(); got != 2 {
		t.Fatalf("process census scans = %d, want 2", got)
	}
}

func (fixture *linuxProcessCensusCancellationFixture) releaseFirst() {
	fixture.releaseFirstOnce.Do(func() { close(fixture.allowFirstExit) })
}

func (fixture *linuxProcessCensusCancellationFixture) cleanup(t *testing.T) {
	t.Helper()
	fixture.firstCancel()
	fixture.releaseFirst()
	if !waitForLinuxProcessCensusSignal(fixture.firstFinished) {
		t.Error("census scan did not finish during cleanup")
		<-fixture.firstFinished
	}
	<-fixture.firstObserverDone
	select {
	case <-fixture.secondLaunched:
		if !waitForLinuxProcessCensusSignal(fixture.secondObserverDone) {
			t.Error("fresh observer did not finish during cleanup")
			<-fixture.secondObserverDone
		}
	default:
	}
}

func waitForLinuxProcessCensusSignal(signal <-chan struct{}) bool {
	timer := time.NewTimer(hanglimit.Duration)
	defer timer.Stop()
	select {
	case <-signal:
		return true
	case <-timer.C:
		return false
	}
}

func waitForLinuxCensusWaiters(t *testing.T, broker *Broker, want int) {
	t.Helper()
	deadline := time.Now().Add(hanglimit.Duration)
	for time.Now().Before(deadline) {
		broker.mu.Lock()
		call := broker.active
		got := 0
		if call != nil {
			got = call.waiters
		}
		broker.mu.Unlock()
		if got == want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("process census waiters did not reach %d", want)
}
