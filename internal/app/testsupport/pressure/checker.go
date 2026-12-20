package pressure

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
)

// Checker returns its scripted results in order, then clear assessments.
// Forbidden makes any call fail the test.
type Checker struct {
	t       *testing.T
	script  Script
	onCheck func()
	mu      sync.Mutex
	checks  int
	scopes  int
	order   []string
}

type Script struct {
	Forbidden   bool
	Assessments []func() resourceadmission.Assessment
	Scope       resourceadmission.Scope
	Err         error
}

func New(t *testing.T, script Script) *Checker {
	script.Assessments = slices.Clone(script.Assessments)
	return &Checker{t: t, script: script}
}

func (r *Checker) OnCheck(f func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onCheck = f
}

func (r *Checker) Order() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.order)
}

func (r *Checker) Check(context.Context, resourceadmission.TargetResolver) (resourceadmission.Assessment, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.script.Forbidden {
		r.t.Error("resource check invoked by a command that must not sample")
	}
	r.checks++
	r.order = append(r.order, "check")
	if r.onCheck != nil {
		r.onCheck()
	}
	if r.script.Err != nil {
		return resourceadmission.Assessment{}, r.script.Err
	}
	if r.checks <= len(r.script.Assessments) {
		return r.script.Assessments[r.checks-1](), nil
	}
	return testClearAssessment(time.Now()), nil
}

func (r *Checker) Scope(context.Context, resourceadmission.TargetResolver) (resourceadmission.Scope, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.script.Forbidden {
		r.t.Error("resource scope invoked by a command that must not sample")
	}
	r.scopes++
	r.order = append(r.order, "scope")
	return r.script.Scope, nil
}

// SampledOnceBeforeRefresh reports that admission took exactly one check
// before its freshness scope; a later check is only the age-based refresh.
func (r *Checker) SampledOnceBeforeRefresh() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.order) >= 2 && r.order[0] == "check" && r.order[1] == "scope" && r.scopes == 1
}

func (r *Checker) Calls() (checks, scopes int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.checks, r.scopes
}
