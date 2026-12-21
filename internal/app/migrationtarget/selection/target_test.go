package selection

import (
	"bytes"
	"testing"

	generationfixture "github.com/hishamkaram/delegation-layer/internal/app/migrationtarget/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"

	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestPreparedTargetBeforePrivateJournalKeepsExactSelection(t *testing.T) {
	first := generationfixture.Binding(t.TempDir(), "first", true)
	second := generationfixture.Binding(t.TempDir(), "second", true)
	for _, test := range []struct {
		name      string
		proposals []supervisorref.SupervisorRef
		published supervisorref.SupervisorRef
		found     bool
		want      supervisorref.SupervisorRef
	}{
		{"unique", []supervisorref.SupervisorRef{first}, second, true, first},
		{"identical proposals", []supervisorref.SupervisorRef{first, first}, supervisorref.SupervisorRef{}, false, first},
		{"exact published", []supervisorref.SupervisorRef{first, second}, second, true, second},
	} {
		t.Run(test.name, func(t *testing.T) {
			before, err := controlrecord.MarshalCanonical(test.proposals)
			if err != nil {
				t.Fatal(err)
			}
			selected, decision, err := selectPreparedTargetBeforePrivateJournal(test.proposals, test.published, test.found)
			if err != nil || decision != Recorded || selected != test.want {
				t.Fatalf("accepted target changed: %+v %v", selected, err)
			}
			after, err := controlrecord.MarshalCanonical(test.proposals)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Fatal("selection rewrote prepared records")
			}
		})
	}
}

func TestPreparedTargetBeforePrivateJournalLeavesAmbiguityToCurrentResolver(t *testing.T) {
	first := generationfixture.Binding(t.TempDir(), "first", true)
	second := generationfixture.Binding(t.TempDir(), "second", true)
	unrelated := generationfixture.Binding(t.TempDir(), "unrelated", true)
	selected, decision, err := selectPreparedTargetBeforePrivateJournal([]supervisorref.SupervisorRef{first, second}, unrelated, true)
	if selected != (supervisorref.SupervisorRef{}) || decision != Undecided || err != nil {
		t.Fatalf("ambiguous proposals manufactured private authority: %+v decision=%v err=%v", selected, decision, err)
	}
}
