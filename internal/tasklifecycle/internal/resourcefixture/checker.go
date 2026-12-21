package resourcefixture

import (
	"context"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
)

// Script returns its assessments in order and counts every call.
// A nil script makes any use a test failure.
type Script struct {
	t           *testing.T
	assessments []resourceadmission.Assessment
	scope       resourceadmission.Scope
	checks      int
	scopes      int
	onCheck     func()
}

func (s *Script) Check(context.Context, resourceadmission.TargetResolver) (resourceadmission.Assessment, error) {
	if s.checks >= len(s.assessments) {
		s.t.Fatalf("unexpected resource check %d", s.checks+1)
	}
	s.checks++
	if s.onCheck != nil {
		s.onCheck()
	}
	return s.assessments[s.checks-1], nil
}

func (s *Script) Scope(context.Context, resourceadmission.TargetResolver) (resourceadmission.Scope, error) {
	s.scopes++
	return s.scope, nil
}

// New creates a scripted resource checker whose counts are read by the test owner.
func New(t *testing.T, scope resourceadmission.Scope, onCheck func(), assessments ...resourceadmission.Assessment) *Script {
	return &Script{t: t, scope: scope, onCheck: onCheck, assessments: assessments}
}
func (s *Script) Checks() int { return s.checks }
func (s *Script) Scopes() int { return s.scopes }
func Clear(at time.Time) resourceadmission.Assessment {
	return resourceadmission.NewAssessment(at, resourceadmission.Scope{}, resourceadmission.Findings{})
}

func Pressure(at time.Time) resourceadmission.Assessment {
	return resourceadmission.NewAssessment(at, resourceadmission.Scope{}, resourceadmission.Findings{
		Pressures:   []resourceadmission.Pressure{{Metric: resourceadmission.MetricHostMemory, Basis: resourceadmission.BasisCritical}},
		Unavailable: []resourceadmission.Unavailable{{Metric: resourceadmission.MetricHostCPU, Reason: resourceadmission.ReasonDeadline}},
	})
}
