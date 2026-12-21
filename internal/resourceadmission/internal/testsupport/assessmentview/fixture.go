package assessmentview

import (
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
)

func Pressures(a resourceadmission.Assessment) map[resourceadmission.Metric]resourceadmission.Basis {
	out := map[resourceadmission.Metric]resourceadmission.Basis{}
	for _, p := range a.Pressures() {
		out[p.Metric] = p.Basis
	}
	return out
}

func Unavailable(a resourceadmission.Assessment) map[resourceadmission.Metric]resourceadmission.Reason {
	out := map[resourceadmission.Metric]resourceadmission.Reason{}
	for _, u := range a.Unavailable() {
		out[u.Metric] = u.Reason
	}
	return out
}
