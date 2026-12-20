package submission_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/submitfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func TestAdmissionOnlyObservationIsReadOnlyAndRequiresNoReceipt(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Supervised(t, store.RootID, store.CreateTask)
	submitfixture.Submit[*taskdir.SubmissionPermit](t, td)
	before, err := os.ReadDir(td.Dir)
	testassert.Must(t, err)
	eligible, err := td.ReadAdmissionOnlyContext(t.Context())
	testassert.Must(t, err)
	if !eligible {
		t.Fatal("submitted task without execution evidence did not offer explicit cancellation")
	}
	after, err := os.ReadDir(td.Dir)
	testassert.Must(t, err)
	if len(before) != len(after) {
		t.Fatal("read-only observation created task files")
	}
	for _, name := range []string{"lifetime", "outcome.json", "operator-disposition.json"} {
		if _, err = os.Stat(filepath.Join(td.Dir, name)); !os.IsNotExist(err) {
			t.Fatalf("observation created %s: %v", name, err)
		}
	}
	submitfixture.Receipt(t, td)
	eligible, err = td.ReadAdmissionOnlyContext(t.Context())
	testassert.Must(t, err)
	if eligible {
		t.Fatal("receipted task was classified admission-only")
	}
}

func TestAdmissionOnlyObservationRejectsExecutionAndUnreadableSubmission(t *testing.T) {
	for _, name := range []string{"provider.start", "submit.json"} {
		t.Run(name, func(t *testing.T) {
			store := storefixture.Open(t, taskdir.InitStore)
			td := taskfixture.Supervised(t, store.RootID, store.CreateTask)
			submitfixture.Submit[*taskdir.SubmissionPermit](t, td)
			testassert.Must(t, os.WriteFile(filepath.Join(td.Dir, name), []byte("invalid"), 0o600))
			eligible, err := td.ReadAdmissionOnlyContext(t.Context())
			if eligible {
				t.Fatal("invalid or execution evidence offered admission-only guidance")
			}
			if name == "submit.json" && err == nil {
				t.Fatal("unreadable submission was treated as absence")
			}
		})
	}
}
