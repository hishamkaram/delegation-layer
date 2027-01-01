package policy

import (
	"errors"
	"testing"
)

func TestKeepingTasksReplacesOnlyCancellation(t *testing.T) {
	for _, test := range []struct {
		saved, once Tasks
		keep        bool
		want        Tasks
	}{
		{"", "", false, Cancel},
		{"", "", true, Wait},
		{Cancel, "", true, Wait},
		{Manual, Cancel, false, Cancel},
		{Cancel, Manual, true, Manual},
		{Wait, "", true, Wait},
		{Ask, "", true, Ask},
		{Manual, "", true, Manual},
	} {
		if got, err := Choose(test.saved, test.once, test.keep); err != nil || got != test.want {
			t.Errorf("saved %q, once %q, keep %v: %q %v", test.saved, test.once, test.keep, got, err)
		}
	}
	if _, err := Choose("other", "", true); !errors.Is(err, ErrChoice) {
		t.Errorf("an unknown choice: %v", err)
	}
}
