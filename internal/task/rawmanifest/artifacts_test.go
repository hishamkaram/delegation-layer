package rawmanifest

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/launchfiles"
)

func TestValidateRawManifestAllowsSafeDeclaredShapeAndRejectsUnsafeExtras(t *testing.T) {
	manifest := []RawManifestEntry{
		{Path: "raw/answer.txt", Size: 0, SHA256: taskdigest.ComputeSHA256(nil)},
		{Path: "raw/stderr", Size: 0, SHA256: taskdigest.ComputeSHA256(nil)},
		{Path: "raw/stdout", Size: 0, SHA256: taskdigest.ComputeSHA256(nil)},
	}
	data, err := controlrecord.MarshalCanonical(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err = ValidateRawManifest(manifest, taskdigest.ComputeSHA256(data)); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"raw/../escape", "raw/nested/file", "raw/.hidden", "raw/stage.0123456789abcdef0123456789abcdef.tmp"} {
		bad := append([]RawManifestEntry(nil), manifest...)
		bad[0].Path = path
		badData, marshalErr := controlrecord.MarshalCanonical(bad)
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		if err = ValidateRawManifest(bad, taskdigest.ComputeSHA256(badData)); !errors.Is(err, task.ErrEvidenceFault) {
			t.Fatalf("unsafe path %q accepted: %v", path, err)
		}
	}
	missing := []RawManifestEntry{manifest[0], manifest[2]}
	missingData, err := controlrecord.MarshalCanonical(missing)
	if err != nil {
		t.Fatal(err)
	}
	if err = ValidateRawManifest(missing, taskdigest.ComputeSHA256(missingData)); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("manifest without stderr accepted: %v", err)
	}
}

func TestRawManifestArtifactCountBoundary(t *testing.T) {
	for _, count := range []int{launchfiles.MaxOutputArtifacts, launchfiles.MaxOutputArtifacts + 1} {
		manifest := make([]RawManifestEntry, 0, count+2)
		for index := range count {
			manifest = append(manifest, RawManifestEntry{Path: "raw/file-" + string(rune('a'+index)), SHA256: taskdigest.ComputeSHA256(nil)})
		}
		manifest = append(manifest, RawManifestEntry{Path: "raw/stderr", SHA256: taskdigest.ComputeSHA256(nil)}, RawManifestEntry{Path: "raw/stdout", SHA256: taskdigest.ComputeSHA256(nil)})
		data, err := controlrecord.MarshalCanonical(manifest)
		if err != nil {
			t.Fatal(err)
		}
		err = ValidateRawManifest(manifest, taskdigest.ComputeSHA256(data))
		if count == launchfiles.MaxOutputArtifacts && err != nil {
			t.Fatalf("valid maximum manifest rejected: %v", err)
		}
		if count > launchfiles.MaxOutputArtifacts && !errors.Is(err, task.ErrEvidenceFault) {
			t.Fatalf("oversized manifest accepted: %v", err)
		}
	}
}
