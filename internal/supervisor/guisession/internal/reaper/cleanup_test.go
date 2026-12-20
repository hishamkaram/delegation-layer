package reaper

import (
	"testing"
)

func TestReaperRemovesOnlyExpiredRequestsWithoutLiveHelper(t *testing.T) {
	cases := []struct {
		state requestState
		want  bool
	}{
		{requestState{}, false},
		{requestState{expired: true}, true},
		{requestState{expired: true, claimed: true, helperPresent: true}, false},
		{requestState{expired: true, claimed: true}, true},
		{requestState{claimed: true}, false},
	}
	for _, tc := range cases {
		if got := tc.state.removable(); got != tc.want {
			t.Fatalf("%+v removable=%t want %t", tc.state, got, tc.want)
		}
	}
}
