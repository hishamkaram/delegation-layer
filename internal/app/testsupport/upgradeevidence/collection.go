package upgradeevidence

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/fixtureturn"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/upgradetarget"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func RequireSuccessor(t *testing.T, td *taskdir.TaskDir, testCase upgradetarget.Case, session string, meta metarecord.MetaRecord) {
	t.Helper()
	outcome := fixtureturn.WithSession(t, td, testCase.Provider, session, meta.Predicate, Successor(testCase, session))
	if testCase.AuthFailure {
		assertOutputUpgradeAuthenticationClassified(t, meta.Predicate, outcome)
		return
	}
	if outcome.Verdict != task.VerdictCommitted {
		t.Errorf("successor collection under %+v: verdict=%q diagnostics=%+v, want the committed current answer", meta.Predicate, outcome.Verdict, outcome.Diagnostics)
		return
	}
	want := successorAnswer(t, testCase, session)
	answer, err := os.ReadFile(filepath.Join(td.Dir, outcome.Payload.Basename))
	if err != nil || string(answer) != want {
		t.Errorf("successor answer=%q err=%v, want %q", answer, err, want)
	}
}

// assertOutputUpgradeAuthenticationClassified requires agy's authentication
// envelope to be rejected under the stable authentication-unavailable class,
// which only the current record revision assigns.
func assertOutputUpgradeAuthenticationClassified(t *testing.T, reference predicateref.PredicateRef, outcome *taskoutcome.OutcomeRecord) {
	t.Helper()
	if outcome.Verdict != task.VerdictRejected || len(outcome.Diagnostics) != 1 || outcome.Diagnostics[0].Code != "authentication-unavailable" {
		t.Errorf("authentication envelope under %+v: verdict=%q diagnostics=%+v, want rejected authentication-unavailable", reference, outcome.Verdict, outcome.Diagnostics)
	}
}
