package nativefixture

import (
	"github.com/hishamkaram/delegation-layer/internal/taskdir/settlementnative"
)

type Observation struct {
	Live bool
	Boot string
}

func (n Observation) CurrentBootID() (string, error)          { return n.Boot, nil }
func (Observation) SameBoot(a, b string) bool                 { return a == b }
func (n Observation) ProcessAbsent(int, string) (bool, error) { return !n.Live, nil }

var _ settlementnative.OperatorDispositionNative = Observation{}
