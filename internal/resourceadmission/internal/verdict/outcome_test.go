package verdict_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/verdict"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
)

func TestOutcomeCombinators(t *testing.T) {
	unknown := verdict.Unknown(resourceadmission.ReasonUnreadable)
	cases := []struct {
		name string
		got  verdict.Outcome
		want verdict.State
	}{
		{"any: hot wins over unknown", verdict.Any([]verdict.Outcome{unknown, verdict.Hot()}), verdict.StateHot},
		{"any: unknown over clear", verdict.Any([]verdict.Outcome{verdict.Clear(), unknown}), verdict.StateUnknown},
		{"any: all clear", verdict.Any([]verdict.Outcome{verdict.Clear(), verdict.Clear()}), verdict.StateClear},
		{"any: empty is clear", verdict.Any(nil), verdict.StateClear},
		{"all: known clear decides over unknown", verdict.All(unknown, verdict.Clear()), verdict.StateClear},
		{"all: known clear decides first", verdict.All(verdict.Clear(), unknown), verdict.StateClear},
		{"all: clear and hot", verdict.All(verdict.Clear(), verdict.Hot()), verdict.StateClear},
		{"all: hot and unknown is unknown", verdict.All(verdict.Hot(), unknown), verdict.StateUnknown},
		{"all: both hot", verdict.All(verdict.Hot(), verdict.Hot()), verdict.StateHot},
	}
	for _, tc := range cases {
		if tc.got.State != tc.want {
			t.Errorf("%s: state = %d, want %d", tc.name, tc.got.State, tc.want)
		}
	}
}

func TestAllOfKeepsTheMissingSideVisibleBesideAKnownClear(t *testing.T) {
	unknown := verdict.Unknown(resourceadmission.ReasonPressureUnavailable)
	for _, got := range []verdict.Outcome{verdict.All(unknown, verdict.Clear()), verdict.All(verdict.Clear(), unknown)} {
		if got.State != verdict.StateClear || got.Reason != resourceadmission.ReasonPressureUnavailable {
			t.Fatalf("outcome = %+v, want clear carrying pressure_unavailable", got)
		}
	}
	if got := verdict.All(verdict.Clear(), verdict.Hot()); got.Reason != "" {
		t.Fatalf("outcome = %+v, want a plain clear", got)
	}
}
