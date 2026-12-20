package prepared_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

func TestRequestHashesUseExactPreparedRecordBytes(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	metaPath := filepath.Join(td.Dir, "meta.json")
	original, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	noncanonical := append([]byte(" \n"), original...)
	if err = os.WriteFile(metaPath, noncanonical, 0o600); err != nil {
		t.Fatal(err)
	}
	_, meta, _, gotMetaHash, err := td.PreparedIdentity()
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := controlrecord.MarshalCanonical(meta)
	if err != nil {
		t.Fatal(err)
	}
	if gotMetaHash != taskdigest.ComputeSHA256(noncanonical) || gotMetaHash == taskdigest.ComputeSHA256(canonical) {
		t.Fatalf("request hash was reconstructed canonically: got=%s", gotMetaHash)
	}
}
