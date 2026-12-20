package pulse

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/pulse/internal/testsupport/pulsemonitor"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/pulse/internal/testsupport/waitfixture"

	"github.com/go-co-op/gocron/v2"
)

func TestSourceCoalescesActualProducerAndCloseQuiesces(t *testing.T) {
	f := producerFixture(t, &pulsemonitor.Completion{Completed: make(chan struct{}, 8)})
	f.monotonic.Advance(time.Hour)
	select {
	case <-f.source.wake:
		t.Fatal("source produced a wake before Start")
	default:
	}
	if jobs := f.scheduler.Jobs(); len(jobs) != 1 {
		t.Fatalf("producer has %d jobs, want one interval job", len(jobs))
	}
	f.source.Start()
	f.source.Start()
	for range 4 {
		f.step(t) // Complete real GoCron runs without consuming any wakes.
	}
	if err := f.source.Wait(waitfixture.Context(t)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-f.source.wake:
		t.Fatal("slow consumer accumulated a backlog instead of one hint")
	default:
	}
	next := waitfixture.Await(t, f.armed)
	if err := f.source.Close(); err != nil {
		t.Fatal(err)
	}
	waitfixture.Await(t, next.Stopped)
	if next.Stop() {
		t.Fatal("Close returned with the next producer timer still armed")
	}
	f.source.Start()
	f.monotonic.Advance(24 * time.Hour)
	if err := f.source.Wait(waitfixture.Context(t)); !errors.Is(err, ErrClosed) {
		t.Fatalf("Wait after Close: %v", err)
	}
	select {
	case <-f.monitor.Completed:
		t.Fatal("producer ran after completed Close")
	default:
	}
}

func TestSourceCloseJoinsActualProducerRun(t *testing.T) {
	monitor := &pulsemonitor.Completion{
		Completed: make(chan struct{}, 1), Entered: make(chan struct{}, 1), Release: make(chan struct{}),
	}
	f := producerFixture(t, monitor)
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(monitor.Release) }) }
	t.Cleanup(release)
	f.source.Start()
	waitfixture.Await(t, f.armed)
	f.monotonic.Advance(time.Second)
	waitfixture.Await(t, monitor.Entered)
	next := waitfixture.Await(t, f.armed)
	done := make(chan error, 1)
	joined := make(chan struct{})
	go func() { defer close(joined); done <- f.source.Close() }()
	t.Cleanup(func() { release(); waitfixture.Await(t, joined) })
	waitfixture.Await(t, next.Stopped) // Shutdown reached GoCron's live producer boundary.
	select {
	case err := <-done:
		t.Fatalf("Close returned before the active run settled: %v", err)
	default:
	}
	release()
	if err := waitfixture.Await(t, done); err != nil {
		t.Fatal(err)
	}
	waitfixture.Await(t, monitor.Completed)
}

func TestSourceNativeProducerAndCanceledWait(t *testing.T) {
	source, err := New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := source.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	canceled, cancel := context.WithCancel(waitfixture.Context(t))
	ctx := &waitfixture.Observed{Context: canceled, Entered: make(chan struct{})}
	done := make(chan error, 1)
	joined := make(chan struct{})
	go func() { defer close(joined); done <- source.Wait(ctx) }()
	t.Cleanup(func() { cancel(); waitfixture.Await(t, joined) })
	waitfixture.Await(t, ctx.Entered)
	cancel()
	if err := waitfixture.Await(t, done); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled wait: %v", err)
	}
	started := time.Now()
	source.Start()
	if err := source.Wait(waitfixture.Context(t)); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed < time.Second {
		t.Fatalf("native pulse fired before its one-second interval: %s", elapsed)
	}
}

func TestSourceCloseReleasesWaitersBeforeStart(t *testing.T) {
	source, err := New()
	if err != nil {
		t.Fatal(err)
	}
	ctx := &waitfixture.Observed{Context: waitfixture.Context(t), Entered: make(chan struct{})}
	done := make(chan error, 1)
	joined := make(chan struct{})
	go func() { defer close(joined); done <- source.Wait(ctx) }()
	t.Cleanup(func() {
		if closeErr := source.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		waitfixture.Await(t, joined)
	})
	waitfixture.Await(t, ctx.Entered)
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	if err := waitfixture.Await(t, done); !errors.Is(err, ErrClosed) {
		t.Fatalf("waiting consumer was not released: %v", err)
	}
}

type faultyProducer struct {
	registerErr error
	shutdownErr error
	starts      int
	shutdowns   int
}

func (p *faultyProducer) NewJob(gocron.JobDefinition, gocron.Task, ...gocron.JobOption) (gocron.Job, error) {
	return nil, p.registerErr
}

func (p *faultyProducer) Start() { p.starts++ }

func (p *faultyProducer) Shutdown() error {
	p.shutdowns++
	return p.shutdownErr
}

func TestSourceRetainsRegistrationAndShutdownErrors(t *testing.T) {
	registerFault := errors.New("register interval job")
	shutdownFault := errors.New("producer shutdown")
	producer := &faultyProducer{registerErr: registerFault, shutdownErr: shutdownFault}
	source, err := newSource(producer)
	if source != nil || !errors.Is(err, registerFault) || !errors.Is(err, shutdownFault) || producer.shutdowns != 1 {
		t.Fatalf("failed registration lost cleanup: source=%v err=%v shutdowns=%d", source, err, producer.shutdowns)
	}
	producer = &faultyProducer{shutdownErr: shutdownFault}
	source, err = newSource(producer)
	if err != nil {
		t.Fatal(err)
	}
	source.Start()
	source.Start()
	for range 2 {
		if err := source.Close(); !errors.Is(err, shutdownFault) {
			t.Fatalf("Close lost original shutdown fault: %v", err)
		}
	}
	source.Start()
	if producer.starts != 1 || producer.shutdowns != 1 {
		t.Fatalf("lifecycle repeated: starts=%d shutdowns=%d", producer.starts, producer.shutdowns)
	}
	if err := source.Wait(waitfixture.Context(t)); !errors.Is(err, ErrClosed) || !errors.Is(err, shutdownFault) {
		t.Fatalf("Wait hid producer fault: %v", err)
	}
}
