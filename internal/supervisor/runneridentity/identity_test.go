package runneridentity

import (
	"path/filepath"
	"strings"
	"testing"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	fixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	fixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

func TestManagedRunnerExecutableSkipsExternalCustomRunner(t *testing.T) {
	root := fixturepaths.CanonicalTempDir(t)
	custom := filepath.Join(fixturepaths.CanonicalTempDir(t), "custom-delegate-run")
	fixtureexecutable.WriteExecutable(t, custom, "custom runner")
	if ManagedRunnerExecutable(root, custom, taskmeta.RunnerOwnershipCustom) {
		t.Fatal("external custom runner was classified as a managed Delegation Layer runner")
	}
}

func TestManagedRunnerExecutablePreservesAmbiguousRemovedLegacyRunner(t *testing.T) {
	root := fixturepaths.CanonicalTempDir(t)
	removed := filepath.Join(fixturepaths.CanonicalTempDir(t), "delegate-run")
	if ManagedRunnerExecutable(root, removed, "") {
		t.Fatal("ambiguous removed legacy runner was guessed to be managed")
	}
	if ManagedRunnerExecutable(root, removed, taskmeta.RunnerOwnershipCustom) {
		t.Fatal("explicitly custom runner was reclassified as managed")
	}
	custom := filepath.Join(fixturepaths.CanonicalTempDir(t), "custom-runner")
	if ManagedRunnerExecutable(root, custom, "") {
		t.Fatal("missing custom runner was classified as managed")
	}
	removedStateRunner := filepath.Join(root, ".supervisor", "delegate-run"+"-"+strings.Repeat("a", 64))
	if !ManagedRunnerExecutable(root, removedStateRunner, "") {
		t.Fatal("removed immutable state runner lost its durable managed identity")
	}
}

func TestManagedInspectionWorkerRequiresRecordedOwnership(t *testing.T) {
	root := fixturepaths.CanonicalTempDir(t)
	path := filepath.Join(root, ".supervisor", "delegate-run"+"-"+strings.Repeat("a", 64))
	for _, ownership := range []string{taskmeta.RunnerOwnershipManaged, taskmeta.RunnerOwnershipCustom, ""} {
		got := ManagedInspectionWorkerExecutable(inspectioncontract.Binding{WorkerExecutable: path, RunnerOwnership: ownership})
		if got != (ownership == taskmeta.RunnerOwnershipManaged) {
			t.Fatalf("ownership %q classified managed=%t", ownership, got)
		}
	}
}
