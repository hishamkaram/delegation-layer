package prepared_test

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
)

func TestPreparedIdentityUsesActualRecordBytes(t *testing.T) {
	fixtureStore := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Supervised(t, fixtureStore.RootID, fixtureStore.CreateTask)
	path := filepath.Join(td.Dir, "meta.json")
	original := testfiles.Read(t, path)
	noncanonical := append([]byte(" \n"), original...)
	testfiles.Write(t, path, noncanonical)
	_, meta, specHash, metaHash, err := td.PreparedIdentity()
	testassert.Must(t, err)
	canonical, err := controlrecord.MarshalCanonical(meta)
	testassert.Must(t, err)
	if bytes.Equal(canonical, noncanonical) || metaHash == taskdigest.ComputeSHA256(canonical) {
		t.Fatal("byte identity was reconstructed from decoded fields")
	}
	if metaHash != taskdigest.ComputeSHA256(noncanonical) || specHash != taskdigest.ComputeSHA256(testfiles.Read(t, filepath.Join(td.Dir, "task.json"))) {
		t.Fatal("prepared identity does not describe actual record bytes")
	}
	permit, err := td.PrepareSubmission(meta.SupervisorConfig)
	testassert.Must(t, err)
	record, err := permit.Record()
	testassert.Must(t, err)
	testassert.Must(t, permit.Release())
	if record.MetaSHA256 != metaHash || record.SpecSHA256 != specHash {
		t.Fatal("inspection identity differs from durable admission binding")
	}
}
