package git

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	workspaceartifact "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitfixture"
)

func TestExportCapturePreservesBinaryBytesAndNULMetadata(t *testing.T) {
	fixture := newCheckoutFixture(t)
	patch := []byte("diff --git a/x b/x\n@@ -1 +1 @@\n-\x00\xff  \n")
	nameStatus := []byte("M\x00x with space\x00")
	runner := newRepositoryFixtureRunner(fixture.root, fixture.checkout.Workdir, fixture.checkout.AdminDir, gitfixture.BaseOID)
	runner.handler = func(command *exec.Cmd) error {
		args := command.Args[3:]
		if len(args) > 0 && args[0] == "diff" {
			if slices.Contains(args, "--name-status") {
				return gitfixture.WriteOutput(command, string(nameStatus))
			}
			_, err := command.Stdout.Write(patch)
			return err
		}
		return fixture.command(command)
	}
	git := Git{Runner: runner}
	export, err := git.ExportCapture(context.Background(), fixture.checkout, capturecontract.CaptureCandidate{BaseOID: gitfixture.BaseOID, ObservedHEAD: gitfixture.HeadOID, TreeOID: gitfixture.TreeOID}, fixture.scratch)
	if err != nil {
		t.Fatal(err)
	}
	assertExportArtifacts(t, export, patch, nameStatus)
	again, err := git.ExportCapture(context.Background(), fixture.checkout, capturecontract.CaptureCandidate{BaseOID: gitfixture.BaseOID, ObservedHEAD: gitfixture.HeadOID, TreeOID: gitfixture.TreeOID}, fixture.scratch)
	if err != nil {
		t.Fatal(err)
	}
	if again.Patch.Path != export.Patch.Path || again.NameStatus.Path != export.NameStatus.Path {
		t.Fatalf("artifact paths changed across replay: first=%+v second=%+v", export, again)
	}
}

func assertExportArtifacts(t *testing.T, export capturecontract.CaptureExport, patch, nameStatus []byte) {
	t.Helper()
	gotPatch, err := os.ReadFile(export.Patch.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotPatch, patch) || export.Patch.Length != int64(len(patch)) || export.Patch.SHA256 != gitfixture.Digest(patch) {
		t.Fatalf("patch artifact = %+v, bytes = %q", export.Patch, gotPatch)
	}
	if filepath.Base(export.Patch.Path) != "diff.patch" {
		t.Fatalf("patch artifact path = %q, want deterministic diff.patch", export.Patch.Path)
	}
	gotNameStatus, err := os.ReadFile(export.NameStatus.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotNameStatus, nameStatus) || export.NameStatus.SHA256 != gitfixture.Digest(nameStatus) {
		t.Fatalf("name-status artifact = %+v, bytes = %q", export.NameStatus, gotNameStatus)
	}
	if filepath.Base(export.NameStatus.Path) != "name-status.z" {
		t.Fatalf("name-status artifact path = %q, want deterministic name-status.z", export.NameStatus.Path)
	}
}

func TestExportCaptureOmitsOversizedArtifactWithoutTruncation(t *testing.T) {
	fixture := newCheckoutFixture(t)
	overLimit := bytes.Repeat([]byte{'x'}, int(workspaceartifact.ArtifactLimit)+1)
	runner := newRepositoryFixtureRunner(fixture.root, fixture.checkout.Workdir, fixture.checkout.AdminDir, gitfixture.BaseOID)
	runner.handler = func(command *exec.Cmd) error {
		args := command.Args[3:]
		if len(args) > 0 && args[0] == "diff" {
			if slices.Contains(args, "--name-status") {
				return gitfixture.WriteOutput(command, "M\x00file\x00")
			}
			_, err := command.Stdout.Write(overLimit)
			return err
		}
		return fixture.command(command)
	}
	git := Git{Runner: runner}
	export, err := git.ExportCapture(context.Background(), fixture.checkout, capturecontract.CaptureCandidate{BaseOID: gitfixture.BaseOID, ObservedHEAD: gitfixture.HeadOID, TreeOID: gitfixture.TreeOID}, fixture.scratch)
	if err != nil {
		t.Fatal(err)
	}
	if !export.Patch.Omitted() || export.Patch.OmittedReason != "limit" || export.Patch.Path != "" || export.Patch.Length != 0 || export.Patch.SHA256 != "" {
		t.Fatalf("oversized patch artifact = %+v", export.Patch)
	}
}
