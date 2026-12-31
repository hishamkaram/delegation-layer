package selection_test

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/interaction/selection"
)

func TestLimitsAnAnswerCouldMeet(t *testing.T) {
	for _, test := range []struct {
		name               string
		limit              selection.Limit
		multiple, freeText bool
		offered            int
		valid              bool
	}{
		{name: "none on a single choice", offered: 2, valid: true},
		{name: "on a single choice", limit: selection.Limit{Max: 1}, offered: 2},
		{name: "range", limit: selection.Limit{Min: 1, Max: 2}, multiple: true, offered: 2, valid: true},
		{name: "minimum above maximum", limit: selection.Limit{Min: 2, Max: 1}, multiple: true, offered: 3},
		{name: "negative", limit: selection.Limit{Min: -1}, multiple: true, offered: 3},
		{name: "minimum above the offer", limit: selection.Limit{Min: 3}, multiple: true, offered: 2},
		{name: "typed answers can fill the minimum", limit: selection.Limit{Min: 3}, multiple: true, freeText: true, offered: 2, valid: true},
		{name: "maximum above the offer", limit: selection.Limit{Max: 9}, multiple: true, offered: 2, valid: true},
	} {
		if err := test.limit.Validate(test.multiple, test.freeText, test.offered); test.valid != (err == nil) || !test.valid && !errors.Is(err, selection.ErrInvalid) {
			t.Errorf("%s: %v", test.name, err)
		}
	}
}
