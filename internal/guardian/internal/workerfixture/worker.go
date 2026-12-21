package workerfixture

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"sync"

	guardiantimeline "github.com/hishamkaram/delegation-layer/internal/guardian/internal/testsupport/timeline"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
)

const PID = 303

type Worker struct {
	mu          sync.Mutex
	startCalls  int
	waitCalls   int
	abortRefs   []processidentity.ProcessRef
	abortErrs   []error // consumed one per abort attempt
	absentErrs  []error // consumed one per absence proof attempt
	absentCalls int
	unwaitedPID []int
	startErr    error
	waitErr     error
	waitRelease chan struct{}
	releaseOnce sync.Once
	waitEntered chan struct{}
	timeline    *guardiantimeline.Timeline
}

func (w *Worker) Start(cmd *exec.Cmd) error {
	w.mu.Lock()
	w.startCalls++
	err := w.startErr
	w.mu.Unlock()
	if err == nil {
		cmd.Process = &os.Process{Pid: PID}
	}
	w.timeline.Add("worker-start")
	return err
}

func (w *Worker) Wait(*exec.Cmd) error {
	w.mu.Lock()
	w.waitCalls++
	w.mu.Unlock()
	close(w.waitEntered)
	w.timeline.Add("worker-wait")
	<-w.waitRelease
	w.mu.Lock()
	err := w.waitErr
	w.mu.Unlock()
	w.timeline.Add("worker-exited")
	return err
}

// Abort simulates the exact-identity kill of an unacknowledged worker: the
// killed child's Wait then returns.
func (w *Worker) Abort(_ context.Context, ref processidentity.ProcessRef) error {
	w.mu.Lock()
	w.abortRefs = append(w.abortRefs, ref)
	var err error
	if len(w.abortErrs) != 0 {
		err, w.abortErrs = w.abortErrs[0], w.abortErrs[1:]
	}
	w.mu.Unlock()
	w.timeline.Add("worker-abort")
	if err == nil {
		w.Release()
	}
	return err
}

// AwaitAbsent simulates the exact-identity absence proof of a worker whose
// Wait failed before reaping it.
func (w *Worker) AwaitAbsent(context.Context, processidentity.ProcessRef) error {
	w.mu.Lock()
	w.absentCalls++
	var err error
	if len(w.absentErrs) != 0 {
		err, w.absentErrs = w.absentErrs[0], w.absentErrs[1:]
	}
	w.mu.Unlock()
	if err == nil {
		w.timeline.Add("worker-absent")
	}
	return err
}

func (w *Worker) AwaitPIDVacant(ctx context.Context, pid int) error {
	if pid != PID {
		return errors.New("unexpected fixture worker PID")
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-w.waitRelease:
		return nil
	}
}

func (w *Worker) KillUnwaited(cmd *exec.Cmd) error {
	w.mu.Lock()
	w.unwaitedPID = append(w.unwaitedPID, cmd.Process.Pid)
	entered := w.waitCalls
	w.mu.Unlock()
	if entered != 0 {
		return errors.New("unwaited kill after the worker Wait began")
	}
	w.timeline.Add("worker-kill-unwaited")
	w.Release()
	return nil
}

func (w *Worker) Aborts() ([]processidentity.ProcessRef, []int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.abortRefs), slices.Clone(w.unwaitedPID)
}

func (w *Worker) Release() {
	w.releaseOnce.Do(func() { close(w.waitRelease) })
}

func (w *Worker) SetWaitError(err error) {
	w.mu.Lock()
	w.waitErr = err
	w.mu.Unlock()
}

func (w *Worker) Counts() (start, wait int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.startCalls, w.waitCalls
}

func New(timeline *guardiantimeline.Timeline, startErr error) *Worker {
	return &Worker{
		startErr:    startErr,
		waitRelease: make(chan struct{}),
		waitEntered: make(chan struct{}),
		timeline:    timeline,
	}
}

func (w *Worker) WaitEntered() <-chan struct{} { return w.waitEntered }

func (w *Worker) FailAbsence(err error) {
	w.mu.Lock()
	w.absentErrs = []error{err}
	w.mu.Unlock()
}

func (w *Worker) FailAborts(errs ...error) {
	w.mu.Lock()
	w.abortErrs = slices.Clone(errs)
	w.mu.Unlock()
}

func (w *Worker) AbsenceCalls() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.absentCalls
}
