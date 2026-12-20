package metarecord

import (
	"bytes"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/launchfiles"
	"github.com/hishamkaram/delegation-layer/internal/task/rawmanifest"
)

func TestMetaRecordValidatesAndRoundTripsDeclarations(t *testing.T) {
	meta := fixtureMeta(t)
	meta.InputFiles = []launchfiles.InputFile{{Name: "empty-mcp.json", ArgumentIndex: 1, Content: `{"mcpServers":{}}`}}
	meta.OutputArtifacts = []launchfiles.OutputArtifact{{Name: "last-message.txt", ArgumentIndex: 3}}
	meta.OutputWriterContract = launchfiles.OutputWriterProcessExitEOF
	if err := ValidateMetaRecord(&meta); err != nil {
		t.Fatal(err)
	}
	data, err := controlrecord.MarshalCanonical(meta)
	if err != nil {
		t.Fatal(err)
	}
	var decoded MetaRecord
	if err = controlrecord.DecodeStrict(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if !launchfiles.CompareInputFiles(meta.InputFiles, decoded.InputFiles) || !launchfiles.CompareOutputArtifacts(meta.OutputArtifacts, decoded.OutputArtifacts) || decoded.OutputWriterContract != launchfiles.OutputWriterProcessExitEOF {
		t.Fatalf("declarations did not round-trip: %+v", decoded)
	}
}

func TestMetaRecordPreservesExplicitEmptyEnvironment(t *testing.T) {
	meta := fixtureMeta(t)
	meta.Environment = []string{}
	meta.EnvironmentRecorded = true
	data, err := controlrecord.MarshalCanonical(meta)
	if err != nil {
		t.Fatal(err)
	}
	var decoded MetaRecord
	if err = controlrecord.DecodeStrict(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Environment != nil || !decoded.EnvironmentRecorded {
		t.Fatalf("explicit empty environment marker was not preserved: environment=%#v recorded=%v", decoded.Environment, decoded.EnvironmentRecorded)
	}
}

func TestMetaRecordRequiresCanonicalDeclarationOrder(t *testing.T) {
	meta := fixtureMeta(t)
	meta.InputFiles = []launchfiles.InputFile{
		{Name: "z.json", ArgumentIndex: 1, Content: "z"},
		{Name: "a.json", ArgumentIndex: 2, Content: "a"},
	}
	if err := ValidateMetaRecord(&meta); err == nil {
		t.Fatal("unsorted input declarations were accepted")
	}
	meta.InputFiles = nil
	meta.OutputArtifacts = []launchfiles.OutputArtifact{{Name: "z.txt", ArgumentIndex: 1}, {Name: "a.txt", ArgumentIndex: 2}}
	meta.OutputWriterContract = launchfiles.OutputWriterProcessExitEOF
	if err := ValidateMetaRecord(&meta); err == nil {
		t.Fatal("unsorted output declarations were accepted")
	}
}

func TestLegacyMetaAndManifestBytesRemainTwoStreamOnly(t *testing.T) {
	meta := fixtureMeta(t)
	data, err := controlrecord.MarshalCanonical(meta)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"input_files"`, `"output_artifacts"`, `"output_writer_contract"`} {
		if bytes.Contains(data, []byte(field)) {
			t.Fatalf("legacy metadata unexpectedly contains %s: %s", field, data)
		}
	}
	manifest := []rawmanifest.RawManifestEntry{
		{Path: "raw/stderr", Size: 0, SHA256: taskdigest.ComputeSHA256(nil)},
		{Path: "raw/stdout", Size: 0, SHA256: taskdigest.ComputeSHA256(nil)},
	}
	manifestBytes, err := controlrecord.MarshalCanonical(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err = rawmanifest.ValidateRawManifest(manifest, taskdigest.ComputeSHA256(manifestBytes)); err != nil {
		t.Fatal(err)
	}
}
