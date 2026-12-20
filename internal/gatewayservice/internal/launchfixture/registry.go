// Package launchfixture models launchctl's loaded jobs and observation replies.
package launchfixture

import (
	"errors"
	"fmt"
	"os"
	"sync"
)

type job struct {
	running bool
	exit    int
}

type Registry struct {
	mu             sync.Mutex
	jobs           map[string]job
	starts, prints int
	childErr       error
}

func New() *Registry { return &Registry{jobs: make(map[string]job)} }

// Bootstrap counts a manager launch. SeedRunning only establishes prior state.
func (r *Registry) Bootstrap(target string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.starts++
	r.jobs[target] = job{running: true}
}

func (r *Registry) SeedRunning(target string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.jobs[target] = job{running: true}
}

func (r *Registry) Exit(target string, code int, childErr error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if childErr != nil {
		r.childErr = errors.Join(r.childErr, childErr)
	}
	r.jobs[target] = job{exit: code}
}

func (r *Registry) Present(target string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, found := r.jobs[target]
	return found
}

func (r *Registry) Remove(target string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.jobs, target)
}

func (r *Registry) Starts() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.starts
}

func (r *Registry) Prints() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.prints
}

func (r *Registry) ChildError() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.childErr
}

func (r *Registry) Running() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, job := range r.jobs {
		if job.running {
			return true
		}
	}
	return false
}

func (r *Registry) Observe(verb, target string, claimPID, printFailure int) ([]byte, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if verb == "print" {
		r.prints++
		if printFailure != 0 {
			return nil, printFailure
		}
	}
	job, found := r.jobs[target]
	if !found {
		return nil, 113
	}
	if verb == "bootout" {
		delete(r.jobs, target)
		return nil, 0
	}
	if job.running {
		pid := os.Getpid()
		if claimPID != 0 {
			pid = claimPID
		}
		return fmt.Appendf(nil, "state = running\npid = %d\n", pid), 0
	}
	return fmt.Appendf(nil, "state = not running\nlast exit code = %d\n", job.exit), 0
}
